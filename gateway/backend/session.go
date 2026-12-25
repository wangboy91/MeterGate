package main

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type textContext struct {
	protocol, sessionHash, pinKey, pinned string
	affinity                              int
	reserveTokens                         int64
	started                               time.Time
	firstMS                               *int64
}
type binding struct {
	provider, version string
	until             time.Time
}
type sessionCache struct {
	sync.Mutex
	entries map[string]binding
}

func providerVersion(p Provider) string {
	return digestToken(string(encoded([]string{p.URL, p.Model, p.Supplier, p.Protocol, p.secret})))
}

func (r *request) startSession(f Feature, alias string, routes []string) []string {
	r.started = time.Now()
	session := r.c.GetHeader("X-Session-ID")
	if session == "" {
		session = r.c.GetHeader("X-Claude-Code-Session-Id")
	}
	if session == "" {
		session = str(r.body["session_id"])
	}
	if session == "" {
		session = str(r.body["prompt_cache_key"])
	}
	if session == "" {
		return routes
	}
	require(len(session) <= 256, 400, "invalid_session")
	r.sessionHash = digestToken(string(encoded([]string{r.app, r.feature, r.user, r.caller.keyID, alias, session})))[:32]
	r.affinity = f.Affinity[alias]
	if r.affinity <= 0 {
		return routes
	}
	protocol := r.protocol
	if protocol == "" {
		protocol = "openai-chat"
	}
	r.pinKey = digestToken(string(encoded([]any{r.sessionHash, protocol, f.Epoch[alias]})))
	r.sessions.Lock()
	defer r.sessions.Unlock()
	b, ok := r.sessions.entries[r.pinKey]
	if !ok || !time.Now().Before(b.until) || !has(routes, b.provider) || providerVersion(r.configuration.providers[b.provider]) != b.version {
		return routes
	}
	r.pinned = b.provider
	for i, name := range routes {
		if name == r.pinned {
			copy(routes[1:i+1], routes[:i])
			routes[0] = name
			break
		}
	}
	return routes
}
func (r *request) remember(id string, p Provider) {
	if r.pinKey == "" {
		return
	}
	r.sessions.Lock()
	defer r.sessions.Unlock()
	if r.sessions.entries == nil {
		r.sessions.entries = map[string]binding{}
	}
	if _, exists := r.sessions.entries[r.pinKey]; !exists && len(r.sessions.entries) >= 4096 {
		for k := range r.sessions.entries {
			delete(r.sessions.entries, k)
			break
		}
	}
	r.sessions.entries[r.pinKey] = binding{id, providerVersion(p), time.Now().Add(time.Duration(r.affinity) * time.Minute)}
}
func (r *request) cacheHints(p Provider, payload gin.H) string {
	if r.pinKey == "" || p.CacheHint == "off" {
		return ""
	}
	mode := p.CacheHint
	if mode == "" {
		u, _ := url.Parse(p.URL)
		switch u.Hostname() {
		case "ai-gateway.vercel.sh":
			mode = "session"
		case "api.openai.com", "ark.cn-beijing.volces.com":
			mode = "prompt"
		case "api.anthropic.com":
			mode = "ephemeral"
		}
	}
	if mode == "prompt" && strings.HasPrefix(p.Protocol, "openai-") {
		payload["prompt_cache_key"] = r.pinKey
	}
	if mode == "ephemeral" && p.Protocol == "anthropic" && payload["cache_control"] == nil && !strings.Contains(string(encoded(payload)), "\"cache_control\"") {
		payload["cache_control"] = gin.H{"type": "ephemeral"}
	}
	if mode == "session" {
		return r.pinKey
	}
	return ""
}
func setSession(req *http.Request, key string) {
	if key != "" {
		req.Header.Set("X-Session-Id", key)
	}
}
func (r *request) firstToken() {
	if !r.started.IsZero() && r.firstMS == nil {
		v := time.Since(r.started).Milliseconds()
		r.firstMS = &v
	}
}

// Text bounds are conservative estimates, reconciled against reported usage.
// Unknown delivery continues to consume the reservation.
func (u *unit) admitKey() {
	k := u.caller
	if k.Mode == "" {
		return
	}
	var active int
	var tokens int64
	if k.DailyTokens == 0 {
		check(u.row("select count(*) from requests where app=$1 and access_key_id=$2 and state='running' and id<>$3", u.app, k.keyID, u.id).Scan(&active))
		require(active < k.Concurrency, 429, "key_concurrency")
		return
	}
	check(u.row(`select count(*) filter(where state='running'),
 coalesce(sum(case when o.created>=date_trunc('day',now(),'UTC') then coalesce(t.used,o.token_reserve) else 0 end),0)::bigint
 from requests o left join lateral (select sum(input_units+output_units) as used from attempts where app=o.app and id=o.id) t on true
 where o.app=$1 and o.access_key_id=$2 and (o.created>=date_trunc('day',now(),'UTC') or state='running') and o.id<>$3 and (o.state!='failed' or t.used is not null)`, u.app, k.keyID, u.id).Scan(&active, &tokens))
	require(active < k.Concurrency, 429, "key_concurrency")
	require(k.DailyTokens == 0 || within(tokens, u.reserveTokens, k.DailyTokens), 429, "key_daily_tokens")
}
func (u *unit) keyCostAllows(cap int64) bool {
	if u.caller.MonthlyCost == 0 {
		return true
	}
	var cost int64
	check(u.row(`select coalesce(sum(amount),0)::bigint from daily_budget
 where app=$1 and dimension='key' and subject=$2 and day>=date_trunc('month',now() at time zone 'UTC')::date`, u.app, u.caller.keyID).Scan(&cost))
	return within(cost, cap, u.caller.MonthlyCost)
}
