package main

import (
	"context"

	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type LogPolicy struct {
	Mode string
	Days int
}
type LogRule struct {
	Feature, Alias string
	Policy         LogPolicy
}

func normalizedPolicy(p LogPolicy) LogPolicy {
	if p.Mode == "" {
		return LogPolicy{Mode: "stats", Days: 7}
	}
	return p
}
func validatePolicy(p LogPolicy) {
	require(has([]string{"off", "stats", "content"}, p.Mode) && p.Days >= 1 && p.Days <= 365, 400, "invalid_log_policy")
}
func (s *Server) saveLogPolicy(c *gin.Context) {
	a := currentAdmin(c)
	app := c.Param("app")
	a.access(app)
	var in versioned[struct {
		Policy LogPolicy
		Rules  []LogRule
	}]
	adminBody(c, &in)
	rev := s.changeConfig(c.Request.Context(), a.Username, app, "log.policy", app, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		validatePolicy(in.Value.Policy)
		seen := map[[2]string]bool{}
		require(len(in.Value.Rules) <= 200, 400, "too_many_log_rules")
		for _, rule := range in.Value.Rules {
			_, ok := ap.Features[rule.Feature]
			require(ok && has(ap.Grants, rule.Alias), 400, "invalid_log_rule")
			key := [2]string{rule.Feature, rule.Alias}
			require(!seen[key], 400, "duplicate_item")
			seen[key] = true
			validatePolicy(rule.Policy)
		}
		ap.LogPolicy = in.Value.Policy
		ap.LogRules = in.Value.Rules
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"revision": rev})
}
func (r *request) policy(alias string) LogPolicy {
	if r.caller.LogMode != "" {
		return LogPolicy{Mode: r.caller.LogMode, Days: r.caller.LogDays}
	}
	app := r.configuration.apps[r.app]
	for _, rule := range app.LogRules {
		if rule.Feature == r.feature && rule.Alias == alias {
			return rule.Policy
		}
	}
	return normalizedPolicy(app.LogPolicy)
}
func redactLog(v any) any {
	switch value := v.(type) {
	case gin.H:
		return redactLog(map[string]any(value))
	case map[string]any:
		out := map[string]any{}
		for k, v := range value {
			l := strings.ToLower(k)
			if l == "session_id" || l == "prompt_cache_key" || l == "audio" || l == "wav_base64" || strings.HasSuffix(l, "url") || strings.Contains(l, "key") || strings.Contains(l, "password") || strings.Contains(l, "secret") || strings.Contains(l, "authorization") || strings.Contains(l, "token") && l != "prompt_tokens" && l != "completion_tokens" && l != "total_tokens" {
				out[k] = "[redacted]"
			} else {
				out[k] = redactLog(v)
			}
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = redactLog(item)
		}
		return out
	case json.RawMessage:
		var decoded any
		if json.Unmarshal(value, &decoded) == nil {
			return redactLog(decoded)
		}
		return nil
	case []json.RawMessage:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = redactLog(item)
		}
		return out
	case []gin.H:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = redactLog(item)
		}
		return out
	default:
		return v
	}
}
func preview(v any) string {
	b := encoded(redactLog(v))
	if len(b) > 8192 {
		b = b[:8192]
		for !utf8.Valid(b) {
			b = b[:len(b)-1]
		}
		return string(b) + "…"
	}
	return string(b)
}

// Keep the queue bounded and enqueue only the already-redacted preview.
// Never retain the gin context or credentials after the HTTP request ends.
type logEntry struct {
	app, id, alias, mode string
	body                 any
	expires              time.Time
	final                bool
}

func (r *request) captureLog(alias string, response any, final bool) {
	defer func() {
		if recover() != nil {
			log.Print("optional call log failed")
		}
	}()
	p := r.policy(alias)
	e := logEntry{app: r.app, id: r.id, alias: alias, mode: p.Mode, final: final}
	if final {
		// A media poll has no caller. The stored policy still controls
		// whether its redacted response can be written.
		if r.caller.keyID != "" && p.Mode != "content" {
			return
		}
		if response != nil {
			e.body = preview(response)
		}
	} else {
		if p.Mode == "off" {
			return
		}
		e.expires = time.Now().Add(time.Duration(p.Days) * 24 * time.Hour)
		if p.Mode == "content" {
			e.body = preview(r.body)
		}
	}
	if r.logQueue == nil {
		r.writeLogs([]logEntry{e})
		return
	}
	select {
	case r.logQueue <- e:
	default:
		log.Print("optional call log queue full")
	}
}

func (s *Server) writeLogs(entries []logEntry) {
	batch := &pgx.Batch{}
	for _, e := range entries {
		if e.final {
			batch.Queue("update request_logs set response_body=$3 where app=$1 and id=$2 and mode='content' and expires>now()", e.app, e.id, e.body)
		} else {
			batch.Queue("insert into request_logs(app,id,alias,mode,request_body,expires) values($1,$2,$3,$4,$5,$6) on conflict do nothing", e.app, e.id, e.alias, e.mode, e.body, e.expires)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.pool.SendBatch(ctx, batch).Close(); err != nil {
		log.Printf("optional call log batch failed (%d)", len(entries))
	}
}

func (s *Server) flushLogs() {
	entries := make([]logEntry, 0, 64)
	for e := range s.logQueue {
		entries = append(entries[:0], e)
		timer := time.NewTimer(25 * time.Millisecond)
	gather:
		for len(entries) < cap(entries) {
			select {
			case next, ok := <-s.logQueue:
				if !ok {
					break gather
				}
				entries = append(entries, next)
			case <-timer.C:
				break gather
			}
		}
		timer.Stop()
		s.writeLogs(entries)
	}
}
func (s *Server) cleanupLogs() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := s.pool.Exec(ctx, `delete from request_logs where (app,id) in (select app,id from request_logs where expires<=now() order by expires limit 200)`)
		cancel()
		if err != nil {
			log.Print("call log cleanup failed")
		}
		<-ticker.C
	}
}
func (s *Server) logDetail(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	var mode string
	var req, resp *string
	var expires time.Time
	e := s.pool.QueryRow(c.Request.Context(), "select mode,request_body,response_body,expires from request_logs where app=$1 and id=$2 and expires>now()", app, id).Scan(&mode, &req, &resp, &expires)
	require(e != pgx.ErrNoRows, 404, "log_not_found")
	check(e)
	c.JSON(200, gin.H{"mode": mode, "request": req, "response": resp, "expires": expires})
}
func (s *Server) publicModels(c *gin.Context) {
	defer adminGuard(c)
	rt := s.state.Load()
	who := rt.authenticate(c)
	expected := c.GetHeader("X-MeterGate-Application")
	require(expected == "" || expected == who.app, 403, "application_denied")
	out := []gin.H{}
	app := rt.apps[who.app]
	feature := c.GetHeader("X-Feature-Code")
	if who.boundFeature != "" {
		require(feature == "" || feature == who.boundFeature, 403, "feature_denied")
		feature = who.boundFeature
	}
	for _, alias := range app.Grants {
		a := rt.document.Aliases[alias]
		if a.Disabled || (len(who.aliases) > 0 && !has(who.aliases, alias)) {
			continue
		}
		for code, f := range app.Features {
			if f.Disabled || (feature != "" && feature != code) || !who.allowsFeature(code) {
				continue
			}
			if who.boundFeature != "" && a.Kind != "chat" {
				continue
			}
			if len(who.allowedRoutes(f, alias, rt)) > 0 {
				out = append(out, gin.H{"id": alias, "object": "model", "owned_by": "metergate", "kind": a.Kind})
				break
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": out})
}
