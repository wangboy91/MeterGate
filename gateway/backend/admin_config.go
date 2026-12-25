package main

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type versioned[T any] struct {
	Revision int64
	Value    T
}
type supplierInput struct {
	Name, BaseURL, KeyEnv, Secret string
	Disabled, ClearCredential     bool
}
type appInput struct {
	Name             string
	Daily, UserDaily int64
	Limit, UserLimit int
	Disabled         bool
	Grants           []string
	AssetHosts       []string
	NativeSuppliers  []string
}
type featureInput struct {
	FallbackLanes []string
	Name, Lane    string
	Daily         int64
	Limit         int
	Disabled      bool
}
type routeInput struct {
	Affinity *int
	Clear    bool
	Alias    string
	Order    []string
	Remove   bool
}
type keyInput struct {
	Policy
	Name              string
	Disabled          bool
	Native            bool
	Features, Aliases []string
}

var envName = regexp.MustCompile("^[A-Z_][A-Z0-9_]{0,127}$")

func (s *Server) configurationView(c *gin.Context) {
	a := currentAdmin(c)
	rt := s.state.Load()
	out := gin.H{"revision": rt.revision, "apps": gin.H{}, "suppliers": gin.H{}, "models": gin.H{}, "aliases": gin.H{}}
	apps := out["apps"].(gin.H)
	aliases := out["aliases"].(gin.H)
	models := out["models"].(gin.H)
	suppliers := out["suppliers"].(gin.H)
	allowed := map[string]bool{}
	for id, raw := range rt.document.Apps {
		if a.Role != "platform" && a.App != id {
			continue
		}
		features := gin.H{}
		for code, f := range raw.Features {
			view := gin.H{"Affinity": f.Affinity, "FallbackLanes": f.FallbackLanes, "Name": f.Name, "Disabled": f.Disabled, "Limit": f.Limit, "Lane": f.Lane,
				"Routes": f.Routes, "Effective": rt.apps[id].Features[code].Routes}
			if a.Role == "platform" {
				view["Daily"] = f.Daily
			}
			features[code] = view
		}
		keys := gin.H{}
		for key, k := range raw.Keys {
			policy := k.Policy
			if a.Role != "platform" {
				policy.MonthlyCost = 0
			}
			keys[key] = gin.H{"Policy": policy, "Name": k.Name, "Disabled": k.Disabled, "Features": k.Features, "Aliases": k.Aliases, "Native": k.Native}
		}
		if raw.KeyEnv != "" {
			keys["legacy-call"] = gin.H{"Name": "初始调用 Key", "Legacy": true}
		}
		view := gin.H{"Name": raw.Name, "Disabled": raw.Disabled, "Grants": raw.Grants, "Features": features, "Keys": keys, "NativeSuppliers": raw.NativeSuppliers, "LogPolicy": normalizedPolicy(raw.LogPolicy), "LogRules": raw.LogRules, "Limit": raw.Limit, "UserLimit": raw.UserLimit}
		if a.Role == "platform" {
			view["Daily"] = raw.Daily
			view["UserDaily"] = raw.UserDaily
			view["AssetHosts"] = raw.AssetHosts
		}
		apps[id] = view
		for _, alias := range raw.Grants {
			allowed[alias] = true
		}
	}
	visibleModels := map[string]bool{}
	for id, x := range rt.document.Aliases {
		if a.Role != "platform" && !allowed[id] {
			continue
		}
		aliases[id] = x
		for _, m := range x.Models {
			visibleModels[m] = true
		}
	}
	for id, p := range rt.document.Providers {
		if a.Role != "platform" && !visibleModels[id] {
			continue
		}
		live := rt.providers[id]
		supplier := rt.document.Suppliers[p.Supplier]
		reason := ""
		switch {
		case supplier.Disabled:
			reason = "supplier_disabled"
		case p.Disabled:
			reason = "model_disabled"
		case live.secret == "":
			reason = "credential_missing"
		case p.Model == "REPLACE_WITH_ALLOWED_MODEL":
			reason = "placeholder_model"
		default:
			if until, ok := s.cooldown.Load(id); ok && time.Now().Before(until.(time.Time)) {
				reason = "cooldown"
			}
		}
		view := gin.H{"Name": p.Name, "Supplier": p.Supplier, "SupplierName": supplier.Name, "Model": p.Model, "Kind": p.Kind, "Protocol": p.Protocol, "Lane": p.Lane, "Disabled": p.Disabled || supplier.Disabled, "Available": reason == "", "UnavailableReason": reason}
		voices := make([]string, 0, len(p.Voices))
		for alias := range p.Voices {
			voices = append(voices, alias)
		}
		sort.Strings(voices)
		view["VoiceAliases"] = voices
		view["Sizes"] = p.Sizes
		view["Resolutions"] = p.Resolutions
		view["Aspects"] = p.Aspects
		view["Formats"] = p.Formats
		view["Durations"] = p.Durations
		view["MaxCount"] = p.MaxCount
		view["ReferenceImages"] = p.ReferenceImages
		view["AudioControl"] = p.AudioControl
		if a.Role == "platform" {
			view["Disabled"] = p.Disabled
			view["Path"] = p.Path
			view["QueryPath"] = p.QueryPath
			view["ResourceID"] = p.ResourceID
			view["CostUnit"] = p.CostUnit
			if p.CostUnit == "" {
				view["CostUnit"] = "units"
			}
			view["CacheRead"] = p.CacheRead
			view["CacheWrite"] = p.CacheWrite
			view["CacheHint"] = p.CacheHint
			view["Input"] = p.Input
			view["Output"] = p.Output
			view["Cap"] = p.Cap
			view["Voices"] = p.Voices
		}
		if a.Role != "platform" && has(rt.document.Apps[a.App].NativeSuppliers, p.Supplier) {
			view["NativePath"] = p.Path
		}
		models[id] = view
	}
	if a.Role == "platform" {
		for id, p := range rt.document.Suppliers {
			suppliers[id] = gin.H{"Name": p.Name, "BaseURL": p.BaseURL, "KeyEnv": p.KeyEnv, "Disabled": p.Disabled, "HasCredential": p.Ciphertext != "" || os.Getenv(p.KeyEnv) != ""}
		}
	}
	c.JSON(200, out)
}
func (s *Server) platformSave(c *gin.Context) {
	a := currentAdmin(c)
	a.platform()
	id, section := c.Param("id"), c.Param("section")
	validID(id)
	ctx := c.Request.Context()
	var revision int64
	switch section {
	case "suppliers":
		var in versioned[supplierInput]
		adminBody(c, &in)
		revision = s.changeConfig(ctx, a.Username, "", "supplier.save", id, in.Revision, func(doc *Config) {
			old := doc.Suppliers[id]
			v := in.Value
			require(v.KeyEnv == "" || envName.MatchString(v.KeyEnv) && (v.KeyEnv == old.KeyEnv || v.KeyEnv == "MG_UPSTREAM" || v.KeyEnv == "MG_AUDIO" || strings.HasPrefix(v.KeyEnv, "MG_PROVIDER_")), 400, "invalid_key_env")
			require(len(v.Secret) <= 4096 && !strings.ContainsAny(v.Secret, "\r\n"), 400, "invalid_secret")
			old.Name = v.Name
			old.BaseURL = strings.TrimRight(v.BaseURL, "/")
			old.Disabled = v.Disabled
			if v.ClearCredential {
				old.KeyEnv = ""
				old.Ciphertext = ""
			} else if v.Secret != "" {
				old.Ciphertext = sealSecret(id, v.Secret)
				old.KeyEnv = ""
			} else if old.KeyEnv != v.KeyEnv {
				old.KeyEnv = v.KeyEnv
				old.Ciphertext = ""
			}
			doc.Suppliers[id] = old
		})
	case "models":
		var in versioned[Provider]
		adminBody(c, &in)
		revision = s.changeConfig(ctx, a.Username, "", "model.save", id, in.Revision, func(doc *Config) {
			old, exists := doc.Providers[id]
			v := in.Value
			require(!exists || v.Kind == old.Kind, 400, "model_kind_immutable")
			v.URL = ""
			v.KeyEnv = ""
			doc.Providers[id] = v
		})
	case "aliases":
		var in versioned[Alias]
		adminBody(c, &in)
		revision = s.changeConfig(ctx, a.Username, "", "alias.save", id, in.Revision, func(doc *Config) {
			old, exists := doc.Aliases[id]
			require(!exists || old.Kind == in.Value.Kind, 400, "alias_kind_immutable")
			doc.Aliases[id] = in.Value
			// Remove stale ordering entries when the platform unbinds a candidate.
			for app, ap := range doc.Apps {
				for code, f := range ap.Features {
					if order, ok := f.Routes[id]; ok {
						next := []string{}
						for _, m := range order {
							if has(in.Value.Models, m) {
								next = append(next, m)
							}
						}
						f.Routes[id] = next
						ap.Features[code] = f
					}
				}
				doc.Apps[app] = ap
			}
		})
	case "apps":
		var in versioned[appInput]
		adminBody(c, &in)
		revision = s.changeConfig(ctx, a.Username, id, "application.save", id, in.Revision, func(doc *Config) {
			old := doc.Apps[id]
			v := in.Value
			old.Name = v.Name
			old.Disabled = v.Disabled
			old.Grants = v.Grants
			old.AssetHosts = v.AssetHosts
			old.NativeSuppliers = v.NativeSuppliers
			old.Daily = v.Daily
			old.UserDaily = v.UserDaily
			old.Limit = v.Limit
			old.UserLimit = v.UserLimit
			if old.Features == nil {
				old.Features = map[string]Feature{}
			}
			if old.Keys == nil {
				old.Keys = map[string]AccessKey{}
			}
			for code, f := range old.Features {
				for alias := range f.Routes {
					if !has(v.Grants, alias) {
						delete(f.Routes, alias)
						delete(f.Affinity, alias)
						if f.Epoch == nil {
							f.Epoch = map[string]int64{}
						}
						f.Epoch[alias]++
					}
				}
				old.Features[code] = f
			}
			var rules []LogRule
			for _, rule := range old.LogRules {
				if has(v.Grants, rule.Alias) {
					rules = append(rules, rule)
				}
			}
			old.LogRules = rules
			// Keep explicit key restrictions on revoked aliases, so removing the last
			// restriction can never unintentionally turn a restricted key into all-access.
			doc.Apps[id] = old
		})
	default:
		panic(problem{404, "unknown_section"})
	}
	c.JSON(200, gin.H{"revision": revision})
}
func (s *Server) featureSave(c *gin.Context) {
	a := currentAdmin(c)
	app, code := c.Param("app"), c.Param("id")
	a.access(app)
	validID(code)
	var in versioned[featureInput]
	adminBody(c, &in)
	revision := s.changeConfig(c.Request.Context(), a.Username, app, "feature.save", code, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		f, exists := ap.Features[code]
		v := in.Value
		if !exists {
			f.Routes = map[string][]string{}
			f.Lane = "free"
			f.Daily = ap.Daily
		}
		if a.Role == "platform" {
			f.FallbackLanes = v.FallbackLanes
			f.Lane = v.Lane
			f.Daily = v.Daily
		}
		f.Name = v.Name
		f.Limit = v.Limit
		f.Disabled = v.Disabled
		require(f.Limit <= ap.Limit, 400, "feature_limit_exceeds_app")
		ap.Features[code] = f
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"revision": revision})
}
func (s *Server) routeSave(c *gin.Context) {
	a := currentAdmin(c)
	app, code := c.Param("app"), c.Param("id")
	a.access(app)
	var in versioned[routeInput]
	adminBody(c, &in)
	revision := s.changeConfig(c.Request.Context(), a.Username, app, "route.save", code+"/"+in.Value.Alias, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		f, ok := ap.Features[code]
		require(ok, 404, "unknown_feature")
		alias := in.Value.Alias
		target, ok := doc.Aliases[alias]
		require(ok && has(ap.Grants, alias), 403, "alias_denied")
		if f.Affinity == nil {
			f.Affinity = map[string]int{}
		}
		if f.Epoch == nil {
			f.Epoch = map[string]int64{}
		}
		if in.Value.Clear || in.Value.Remove || in.Value.Affinity != nil && *in.Value.Affinity != f.Affinity[alias] {
			f.Epoch[alias]++
		}
		if in.Value.Affinity != nil {
			f.Affinity[alias] = *in.Value.Affinity
		}
		if in.Value.Remove {
			delete(f.Affinity, alias)
			delete(f.Routes, alias)
		} else {
			validateList(in.Value.Order)
			for _, id := range in.Value.Order {
				require(has(target.Models, id) && (doc.Providers[id].Lane == f.Lane || has(f.FallbackLanes, doc.Providers[id].Lane)), 400, "candidate_denied")
			}
			if f.Routes == nil {
				f.Routes = map[string][]string{}
			}
			f.Routes[alias] = in.Value.Order
		}
		ap.Features[code] = f
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"revision": revision})
}
func validateKey(rt *runtimeConfig, app string, v keyInput) {
	ap := rt.apps[app]
	require(strings.TrimSpace(v.Name) != "" && len(v.Name) <= 120, 400, "invalid_key_name")
	if v.Mode != "" {
		require(v.Expires > time.Now().Unix(), 400, "invalid_expiry")
	}
	validateList(v.Features)
	validateList(v.Aliases)
	for _, code := range v.Features {
		_, ok := ap.Features[code]
		require(ok, 400, "unknown_feature")
	}
	for _, alias := range v.Aliases {
		require(has(ap.Grants, alias), 400, "alias_denied")
	}
	if v.Mode != "" {
		scope := identity{Policy: v.Policy}
		matched := map[string]bool{}
		for _, code := range v.Features {
			f := ap.Features[code]
			accessible := false
			for _, alias := range v.Aliases {
				if !f.Disabled && rt.document.Aliases[alias].Kind == "chat" && len(scope.allowedRoutes(f, alias, rt)) > 0 {
					accessible = true
					matched[alias] = true
				}
			}
			require(accessible, 400, "key_route_mismatch")
		}
		require(len(matched) == len(v.Aliases), 400, "key_route_mismatch")
	}
}
func (s *Server) createAppKey(c *gin.Context) {
	a := currentAdmin(c)
	app := c.Param("app")
	a.access(app)
	var in versioned[keyInput]
	adminBody(c, &in)
	prefix := "mg_"
	if in.Value.Mode != "" {
		prefix += in.Value.Mode + "_"
	}
	token := prefix + randomToken()
	id := "key-" + digestToken(token)[:16]
	rev := s.changeConfig(c.Request.Context(), a.Username, app, "key.create", id, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		require(a.Role == "platform" || in.Value.MonthlyCost == 0, 403, "platform_budget_only")
		validateKey(s.state.Load(), app, in.Value)
		v := in.Value
		if ap.Keys == nil {
			ap.Keys = map[string]AccessKey{}
		}
		ap.Keys[id] = AccessKey{Policy: v.Policy, Name: v.Name, Hash: digestToken(token), Disabled: v.Disabled, Features: v.Features, Aliases: v.Aliases, Native: v.Native}
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"id": id, "token": token, "revision": rev})
}
func (s *Server) updateAppKey(c *gin.Context) {
	a := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	a.access(app)
	var in versioned[keyInput]
	adminBody(c, &in)
	rev := s.changeConfig(c.Request.Context(), a.Username, app, "key.update", id, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		if id == "legacy-call" {
			require(in.Value.Disabled, 400, "legacy_key_disable_only")
			ap.KeyEnv = ""
		} else {
			old, ok := ap.Keys[id]
			require(ok, 404, "unknown_key")
			v := in.Value
			if !v.Disabled {
				validateKey(s.state.Load(), app, v)
			}
			require(old.Mode == v.Mode, 400, "key_role_immutable")
			if a.Role != "platform" {
				v.MonthlyCost = old.MonthlyCost
			}
			old.Generation++
			old.Policy = v.Policy
			old.Name = v.Name
			old.Disabled = v.Disabled
			old.Features = v.Features
			old.Aliases = v.Aliases
			old.Native = v.Native
			ap.Keys[id] = old
		}
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"revision": rev})
}
func (s *Server) activity(c *gin.Context) {
	actor := currentAdmin(c)
	app := c.Query("app")
	if actor.Role != "platform" {
		app = actor.App
	}
	rows, e := s.pool.Query(c.Request.Context(), `select actor,app,action,target,revision,created from config_audit where ($1='' or app=$1) order by seq desc limit 100`, app)
	check(e)
	defer rows.Close()
	c.JSON(200, tableRows(rows, []string{"actor", "app", "action", "target", "revision", "created"}))
}
