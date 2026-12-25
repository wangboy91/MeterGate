package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Supplier struct {
	Name, BaseURL, KeyEnv, Ciphertext string
	Disabled                          bool
}
type Alias struct {
	Name, Kind string
	Models     []string
	Disabled   bool
}
type AccessKey struct {
	Generation int64
	Policy
	Name, Hash        string
	Disabled          bool
	Native            bool
	Features, Aliases []string
}
type runtimeConfig struct {
	revision  int64
	document  Config
	apps      map[string]App
	providers map[string]Provider
	keys      map[[32]byte]identity
}

func has(values []string, value string) bool { return slices.Contains(values, value) }
func cloneConfig(c Config) Config {
	var out Config
	check(json.Unmarshal(encoded(c), &out))
	return out
}
func randomToken() string {
	b := make([]byte, 32)
	_, e := rand.Read(b)
	check(e)
	return base64.RawURLEncoding.EncodeToString(b)
}
func digestToken(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:])
}
func masterCipher() cipher.AEAD {
	key, e := base64.StdEncoding.DecodeString(os.Getenv("MG_MASTER_KEY"))
	require(e == nil && len(key) == 32, 503, "master_key_required")
	block, e := aes.NewCipher(key)
	check(e)
	aead, e := cipher.NewGCM(block)
	check(e)
	return aead
}
func sealSecret(id, secret string) string {
	aead := masterCipher()
	nonce := make([]byte, aead.NonceSize())
	_, e := rand.Read(nonce)
	check(e)
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(secret), []byte(id)))
}
func supplierSecret(id string, s Supplier) string {
	if s.Ciphertext == "" {
		return os.Getenv(s.KeyEnv)
	}
	aead := masterCipher()
	b, e := base64.StdEncoding.DecodeString(s.Ciphertext)
	check(e)
	require(len(b) >= aead.NonceSize(), 503, "credential_unavailable")
	plain, e := aead.Open(nil, b[:aead.NonceSize()], b[aead.NonceSize():], []byte(id))
	require(e == nil, 503, "credential_unavailable")
	return string(plain)
}
func secureURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Opaque == ""
}
func modelProtocol(kind string) string {
	switch kind {
	case "chat":
		return "openai-chat"
	case "speech":
		return "openai-speech"
	case "transcriptions":
		return "openai-transcriptions"
	case "image":
		return "volc-image"
	case "video":
		return "volc-video"
	}
	return ""
}
func validProtocol(kind, protocol string) bool {
	if kind == "chat" {
		return has([]string{"openai-chat", "openai-responses", "anthropic", "gemini"}, protocol)
	}
	switch kind {
	case "image":
		return has([]string{"volc-image", "ali-image", "openai-image"}, protocol)
	case "video":
		return has([]string{"volc-video", "ali-video"}, protocol)
	case "speech":
		return has([]string{"openai-speech", "volc-speech", "ali-speech"}, protocol)
	}
	return protocol != "" && modelProtocol(kind) == protocol
}
func validID(s string) { require(valid.MatchString(s), 400, "invalid_code") }
func validateList(values []string) {
	seen := map[string]bool{}
	for _, id := range values {
		validID(id)
		require(!seen[id], 400, "duplicate_item")
		seen[id] = true
	}
}

// Bootstrap old config.json exactly once, keeping existing IDs, routing settings and
// key environment variables. Platform-managed aliases become the candidate set.
func importConfig(c Config) Config {
	if c.Apps == nil {
		c.Apps = map[string]App{}
	}
	if c.Providers == nil {
		c.Providers = map[string]Provider{}
	}
	if c.Suppliers == nil {
		c.Suppliers = map[string]Supplier{}
	}
	if c.Aliases == nil {
		c.Aliases = map[string]Alias{}
	}
	for id, p := range c.Providers {
		if p.Name == "" {
			p.Name = p.Model
		}
		if p.Protocol == "" {
			p.Protocol = modelProtocol(p.Kind)
		}
		if p.Supplier == "" {
			u, e := url.Parse(p.URL)
			check(e)
			base := u.Scheme + "://" + u.Host
			supplier := "legacy-" + digestToken(base + "|" + p.KeyEnv)[:16]
			if _, exists := c.Suppliers[supplier]; !exists {
				c.Suppliers[supplier] = Supplier{Name: u.Host, BaseURL: base, KeyEnv: p.KeyEnv}
			}
			p.Supplier = supplier
			p.Path = u.EscapedPath()
			if p.Path == "" {
				p.Path = "/"
			}
			p.URL = ""
			p.KeyEnv = ""
		}
		c.Providers[id] = p
	}
	for id, a := range c.Apps {
		if a.Name == "" {
			a.Name = id
		}
		if a.Keys == nil {
			a.Keys = map[string]AccessKey{}
		}
		for code, f := range a.Features {
			if f.Name == "" {
				f.Name = code
			}
			for alias, order := range f.Routes {
				if !has(a.Grants, alias) {
					a.Grants = append(a.Grants, alias)
				}
				v := c.Aliases[alias]
				if v.Name == "" {
					v.Name = alias
				}
				for _, model := range order {
					p, ok := c.Providers[model]
					require(ok, 400, "unknown_model")
					if v.Kind == "" {
						v.Kind = p.Kind
					}
					if !has(v.Models, model) {
						v.Models = append(v.Models, model)
					}
				}
				c.Aliases[alias] = v
			}
			a.Features[code] = f
		}
		c.Apps[id] = a
	}
	return c
}

// Build all derived maps before committing. Published snapshots are read-only;
// requests and media goroutines retain their original version for metering.
func compile(c Config, revision int64) *runtimeConfig {
	rt := &runtimeConfig{revision: revision, document: c, apps: map[string]App{}, providers: map[string]Provider{}, keys: map[[32]byte]identity{}}
	credentials := map[string]string{}
	for id, s := range c.Suppliers {
		validID(id)
		require(s.Name != "" && secureURL(s.BaseURL), 400, "invalid_supplier")
		credentials[id] = supplierSecret(id, s)
	}
	for id, m := range c.Providers {
		validID(id)
		s, ok := c.Suppliers[m.Supplier]
		require(ok && m.Name != "" && m.Model != "" && validProtocol(m.Kind, m.Protocol) && has([]string{"free", "pass", "paid"}, m.Lane), 400, "invalid_model")
		for _, rate := range []*int64{m.CacheRead, m.CacheWrite} {
			require(rate == nil || (*rate >= 0 && *rate <= 1000000), 400, "invalid_cache_rate")
		}
		require(has([]string{"", "off", "prompt", "session", "ephemeral"}, m.CacheHint), 400, "invalid_cache_hint")
		require(m.Cap > 0 && m.Cap <= 1000000000000 && m.Input >= 0 && m.Output >= 0 && m.Input <= 1e9 && m.Output <= 1e9 && (m.Lane != "paid" || m.Input+m.Output > 0), 400, "invalid_cost")
		require(strings.HasPrefix(m.Path, "/") && !strings.HasPrefix(m.Path, "//") && !strings.ContainsAny(m.Path, "?#\\") && !strings.Contains(m.Path, ".."), 400, "invalid_path")
		if m.CostUnit == "" {
			m.CostUnit = "units"
		}
		require(has([]string{"units", "tokens"}, m.CostUnit), 400, "invalid_cost_unit")
		// A media quantity has one rate (per thousand images/seconds/characters).
		if m.Kind != "chat" && m.CostUnit == "units" && m.Lane == "paid" {
			require(m.Input > 0, 400, "invalid_cost")
		}
		m.URL = strings.TrimRight(s.BaseURL, "/") + strings.ReplaceAll(m.Path, "{model}", url.PathEscape(m.Model))
		require(secureURL(m.URL), 400, "invalid_model_url")
		if m.QueryPath != "" {
			require(strings.HasPrefix(m.QueryPath, "/") && !strings.HasPrefix(m.QueryPath, "//") && strings.Contains(m.QueryPath, "{task_id}") && !strings.ContainsAny(m.QueryPath, "?#\\") && !strings.Contains(m.QueryPath, ".."), 400, "invalid_query_path")
		}
		if m.Protocol == "volc-speech" {
			require(m.ResourceID != "", 400, "resource_required")
		}
		require(m.MaxCount >= 0 && m.MaxCount <= 8, 400, "invalid_max_count")
		m.secret = credentials[m.Supplier]
		if s.Disabled || m.Disabled {
			m.secret = ""
		}
		rt.providers[id] = m
	}
	for id, a := range c.Aliases {
		validID(id)
		validateList(a.Models)
		require(a.Name != "" && has([]string{"chat", "speech", "transcriptions", "image", "video"}, a.Kind), 400, "invalid_alias")
		for _, m := range a.Models {
			p, ok := rt.providers[m]
			require(ok && p.Kind == a.Kind, 400, "alias_model_kind")
		}
	}
	reserved := map[[32]byte]bool{}
	addKey := func(hash [32]byte, id identity, active bool) {
		require(!reserved[hash], 400, "duplicate_key")
		reserved[hash] = true
		if active {
			rt.keys[hash] = id
		}
	}
	for id, a := range c.Apps {
		validID(id)
		for _, host := range a.AssetHosts {
			require(strings.ToLower(host) == host && !strings.ContainsAny(host, "/:?#@") && strings.Contains(host, "."), 400, "invalid_asset_host")
		}
		validatePolicy(normalizedPolicy(a.LogPolicy))
		for _, rule := range a.LogRules {
			validatePolicy(rule.Policy)
		}
		validateList(a.Grants)
		validateList(a.NativeSuppliers)
		for _, id := range a.NativeSuppliers {
			_, ok := c.Suppliers[id]
			require(ok, 400, "unknown_supplier")
		}
		require(a.Name != "" && a.Limit > 0 && a.UserLimit > 0 && a.Daily > 0 && a.UserDaily > 0 && a.Daily <= 1e15 && a.UserDaily <= 1e15, 400, "invalid_app")
		for _, alias := range a.Grants {
			_, ok := c.Aliases[alias]
			require(ok, 400, "unknown_alias")
		}
		if secret := os.Getenv(a.KeyEnv); a.KeyEnv != "" && secret != "" {
			require(len(secret) >= 32, 400, "invalid_legacy_key")
			addKey(sha256.Sum256([]byte(secret)), identity{app: id, keyID: "legacy-call"}, !a.Disabled)
		}
		for keyID, k := range a.Keys {
			validID(keyID)
			validatePolicyScope(k.Policy, k.Native, k.Features, k.Aliases)
			validateList(k.Features)
			validateList(k.Aliases)
			b, e := hex.DecodeString(k.Hash)
			require(e == nil && len(b) == 32, 400, "invalid_key_hash")
			var hash [32]byte
			copy(hash[:], b)
			addKey(hash, identity{Policy: k.Policy, app: id, keyID: keyID, features: k.Features, aliases: k.Aliases, native: k.Native}, !a.Disabled && !k.Disabled)
		}
		derived := a
		derived.Features = map[string]Feature{}
		for code, f := range a.Features {
			validID(code)
			require(f.Name != "" && f.Daily > 0 && f.Daily <= 1e15 && f.Limit > 0 && has([]string{"free", "pass", "paid"}, f.Lane), 400, "invalid_feature")
			validateList(f.FallbackLanes)
			for _, lane := range f.FallbackLanes {
				require(has([]string{"free", "pass", "paid"}, lane) && lane != f.Lane, 400, "invalid_lane")
			}
			for _, ttl := range f.Affinity {
				require(ttl >= 0 && ttl <= 1440, 400, "invalid_affinity")
			}
			copy := f
			copy.Routes = map[string][]string{}
			for alias, order := range f.Routes {
				validateList(order)
				if !has(a.Grants, alias) {
					continue
				}
				target, ok := c.Aliases[alias]
				if !ok || target.Disabled {
					continue
				}
				eligible := func(id string) bool {
					return has(target.Models, id) && (rt.providers[id].Lane == f.Lane || has(f.FallbackLanes, rt.providers[id].Lane))
				}
				for _, m := range append(slices.Clone(order), target.Models...) {
					if eligible(m) && !has(copy.Routes[alias], m) {
						copy.Routes[alias] = append(copy.Routes[alias], m)
					}
				}
			}
			derived.Features[code] = copy
		}
		rt.apps[id] = derived
	}
	lanes := map[[32]byte]string{}
	for _, p := range rt.providers {
		if p.secret == "" {
			continue
		}
		h := sha256.Sum256([]byte(p.secret))
		require(!reserved[h] && p.secret != os.Getenv("MG_AUDIT") && (lanes[h] == "" || lanes[h] == p.Lane), 400, "unsafe_credential_reuse")
		lanes[h] = p.Lane
	}
	if secret := os.Getenv("MG_AUDIT"); len(secret) >= 32 {
		require(!reserved[sha256.Sum256([]byte(secret))], 400, "duplicate_audit_key")
	}
	return rt
}

// Reject stale configuration fields instead of implicitly granting access.
func decodeConfig(raw []byte, out *Config) {
	require(json.Valid(raw), 400, "invalid_configuration")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	check(d.Decode(out))
}

func (s *Server) loadConfiguration() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var raw []byte
	var revision int64
	err := s.pool.QueryRow(ctx, "select revision, document from gateway_config where singleton").Scan(&revision, &raw)
	if err == pgx.ErrNoRows {
		require(s.textNode == "", 503, "primary_not_initialized")
		seed := s.Config
		if seed.Apps == nil && seed.Providers == nil && seed.Suppliers == nil && seed.Aliases == nil {
			raw, e := os.ReadFile("config.json")
			if e == nil {
				decodeConfig(raw, &seed)
			} else if !os.IsNotExist(e) {
				check(e)
			}
		}
		initial := importConfig(cloneConfig(seed))
		initialState := compile(initial, 1)
		_, err = s.pool.Exec(ctx, "insert into gateway_config(singleton,revision,document) values(true,1,$1)", encoded(initial))
		check(err)
		s.state.Store(initialState)
		return
	}
	check(err)
	var c Config
	decodeConfig(raw, &c)
	s.state.Store(compile(c, revision))
}
func (s *Server) changeConfig(ctx context.Context, actor, app, action, target string, revision int64, edit func(*Config)) int64 {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	// Complete a configuration transaction even if the editor closes the browser.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	old := s.state.Load()
	require(old.revision == revision, 409, "configuration_changed")
	next := cloneConfig(old.document)
	edit(&next)
	published := compile(next, revision+1)
	tx, e := s.pool.Begin(ctx)
	check(e)
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, "update gateway_config set document=$1,revision=$2,updated_at=now() where singleton and revision=$3", encoded(next), published.revision, revision)
	check(e)
	require(tag.RowsAffected() == 1, 409, "configuration_changed")
	_, e = tx.Exec(ctx, "insert into config_audit(actor,app,action,target,revision) values($1,$2,$3,$4,$5)", actor, app, action, target, published.revision)
	check(e)
	check(tx.Commit(ctx))
	s.publishConfiguration(old, published)
	return published.revision
}

func (s *Server) publishConfiguration(old, published *runtimeConfig) {
	s.state.Store(published)
	// Clear cooldown on changed connection settings without touching in-flight snapshots.
	for id, p := range published.providers {
		previous := old.providers[id]
		if previous.URL != p.URL || previous.secret != p.secret || previous.Model != p.Model || previous.Disabled != p.Disabled {
			s.cooldown.Delete(id)
		}
	}
}

// Only the primary writes configuration. A text node must observe revocations
// before authorizing new calls, even if it missed a configuration change.
func (s *Server) callConfiguration(ctx context.Context) *runtimeConfig {
	snapshot := s.state.Load()
	if s.textNode == "" {
		return snapshot
	}
	var revision int64
	check(s.pool.QueryRow(ctx, "select revision from gateway_config where singleton").Scan(&revision))
	require(snapshot.revision <= revision, 503, "configuration_unavailable")
	if snapshot.revision == revision {
		return snapshot
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	snapshot = s.state.Load()

	if snapshot.revision < revision {
		var raw []byte
		check(s.pool.QueryRow(ctx, "select revision,document from gateway_config where singleton").Scan(&revision, &raw))
		var c Config
		decodeConfig(raw, &c)
		s.publishConfiguration(snapshot, compile(c, revision))
	}
	current := s.state.Load()
	require(current.revision >= revision, 503, "configuration_unavailable")
	return current
}
