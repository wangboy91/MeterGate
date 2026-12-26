package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func within(current, extra, limit int64) bool { return limit > 0 && current <= limit-extra }
func (u *unit) reserve(f Feature, p Provider, id string, n int) bool {
	a := u.configuration.apps[u.app]
	var app, user, feature int64
	check(u.row(`select
 coalesce((select amount from daily_budget where app=$1 and dimension='app' and subject='' and day=(now() at time zone 'UTC')::date),0)::bigint,
 coalesce((select amount from daily_budget where app=$1 and dimension='member' and subject=$2 and day=(now() at time zone 'UTC')::date),0)::bigint,
 coalesce((select amount from daily_budget where app=$1 and dimension='feature' and subject=$3 and day=(now() at time zone 'UTC')::date),0)::bigint`, u.app, u.user, u.feature).Scan(&app, &user, &feature))
	if !u.keyCostAllows(p.Cap) || !within(app, p.Cap, a.Daily) || !within(feature, p.Cap, f.Daily) || !within(user, p.Cap, a.UserDaily) {
		return false
	}
	u.exec("insert into attempts(app,id,n,provider,model,lane,reserved,input_rate,output_rate,protocol,supplier,cost_unit,cache_read_rate,cache_write_rate) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)", u.app, u.id, n, id, p.Model, p.Lane, p.Cap, p.Input, p.Output, p.Protocol, p.Supplier, p.CostUnit, p.CacheRead, p.CacheWrite)
	return true
}
func (u *unit) admit(f Feature) {
	a := u.configuration.apps[u.app]
	var total, member, feature int
	check(u.row("select count(*),count(*) filter(where member=$2),count(*) filter(where feature=$3) from requests where app=$1 and state='running' and id<>$4", u.app, u.user, u.feature, u.id).Scan(&total, &member, &feature))
	require(total < a.Limit && member < a.UserLimit && feature < f.Limit, 429, "busy")
}

func (r *request) plan() Feature {
	f, ok := r.configuration.apps[r.app].Features[r.feature]
	require(ok && !f.Disabled && (len(r.caller.features) == 0 || has(r.caller.features, r.feature)), 403, "feature_denied")
	return f
}

// The unique index arbitrates concurrent calls, including close-before-send.
func (u *unit) createRequest(alias, kind string) gin.H {
	digest := fmt.Sprintf("%x", sha256.Sum256(encoded([]any{u.user, u.feature, alias, kind, u.protocol, u.nativeBody != nil, u.body})))
	tag, e := u.Exec(u.ctx, `insert into requests(app,id,member,feature,alias,modality,digest,state,access_key_id,config_revision,access_mode,session_hash,affinity_hit,token_reserve,execution_node)
 values($1,$2,$3,$4,$5,$6,$7,'running',$8,$9,$10,$11,$12,$13,$14) on conflict(app,id) do nothing`, u.app, u.id, u.user, u.feature, alias, kind, digest, u.caller.keyID, u.configuration.revision, u.caller.accessMode(), u.sessionHash, u.pinned != "", u.reserveTokens, u.textNode)
	check(e)
	if tag.RowsAffected() == 0 {
		var old, state string
		check(u.row("select digest,state from requests where app=$1 and id=$2", u.app, u.id).Scan(&old, &state))
		require(old == digest, 409, "id_conflict")
		return gin.H{"id": u.id, "state": state, "replay": true}
	}
	// Acquire only after the potentially expensive hash and duplicate check.
	// The next READ COMMITTED statement sees preceding nodes' reservations.
	u.lockBudget()
	return nil
}

type result struct {
	written               int64
	terminal              string
	cancelled             bool
	imageCounts           map[string]int64
	providerUsage         map[string]int64
	raw                   []byte
	contentType           string
	status                int
	body                  gin.H
	input, output, cached int64
	spec                  string
	assets                []string
	vendorID              string
	pending               bool
	known                 bool
}

func (r *request) send(p Provider) result {
	if r.nativeBody != nil {
		return r.sendNative(p)
	}
	if p.Kind == "image" || p.Kind == "video" {
		return r.sendMedia(p)
	}
	if p.Kind != "chat" {
		return r.sendAudio(p)
	}
	if r.protocol != "" {
		return r.sendAgent(p)
	}
	if r.body["stream"] == true {
		return r.sendStream(p)
	}
	if p.Protocol != "openai-chat" {
		return r.sendOtherText(p)
	}
	payload := gin.H{"messages": r.body["messages"], "model": p.Model}
	for _, key := range []string{"response_format", "temperature", "max_tokens"} {
		if v, ok := r.body[key]; ok {
			payload[key] = v
		}
	}
	session := r.cacheHints(p, payload)
	req, e := http.NewRequestWithContext(r.c.Request.Context(), "POST", p.URL, bytes.NewReader(encoded(payload)))
	check(e)
	setSession(req, session)
	req.Header.Set("Authorization", "Bearer "+p.secret)
	req.Header.Set("Content-Type", "application/json")
	resp, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	res := result{status: resp.StatusCode}
	if resp.StatusCode != 200 {
		return res
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if e != nil || len(raw) > 2<<20 {
		return res
	}
	m := parseEvent(raw)
	choices := list(m["choices"])
	if len(choices) == 0 {
		return res
	}
	var usage streamUsage
	usage.read(p.Protocol, obj(m["usage"]))
	usage.apply(&res)
	content := str(obj(obj(choices[0])["message"])["content"])
	if content == "" {
		return res
	}
	if format, ok := r.body["response_format"].(map[string]any); ok && str(format["type"]) != "text" && !json.Valid([]byte(content)) {
		return res
	}
	res.body = gin.H{"choices": choices, "object": "chat.completion", "id": r.id, "model": r.body["model"]}
	if res.known {
		res.body["usage"] = gin.H{"prompt_tokens": res.input, "completion_tokens": res.output, "total_tokens": res.input + res.output, "prompt_tokens_details": gin.H{"cached_tokens": res.cached, "cache_write_tokens": res.written}}
	}
	return res
}
func (r *request) call() any {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		panic(problem{429, "busy"})
	}
	f := r.plan()
	r.prepareText()
	alias := str(r.body["model"])
	return r.dispatch(f, alias, "chat", false)
}
func (r *request) dispatch(f Feature, alias, kind string, async bool) any {
	require(len(r.caller.aliases) == 0 || has(r.caller.aliases, alias), 403, "alias_denied")
	var routes []string
	for _, id := range r.caller.allowedRoutes(f, alias, r.configuration) {
		p := r.configuration.providers[id]
		if until, ok := r.cooldown.Load(id); ok && time.Now().Before(until.(time.Time)) {
			continue
		}
		if r.protocol != "" && p.Protocol != r.protocol {
			continue
		}
		if p.Protocol == "anthropic" {
			if format, ok := r.body["response_format"].(map[string]any); ok && str(format["type"]) != "text" {
				continue
			}
		}
		if p.Model != "REPLACE_WITH_ALLOWED_MODEL" && p.Kind == kind && p.secret != "" && r.supportsMedia(p) {
			routes = append(routes, id)
		}
	}
	if kind == "chat" {
		routes = r.startSession(f, alias, routes)
	}
	if len(routes) > 2 {
		routes = routes[:2]
	}
	var replay gin.H
	r.start(func(u *unit) {
		if replay = u.createRequest(alias, kind); replay != nil {
			return
		}
		require(len(routes) > 0, 403, "route_unavailable")
		if kind == "chat" {
			u.admitKey()
		}
		u.admit(f)
		require(u.reserve(f, r.configuration.providers[routes[0]], routes[0], 1), 429, "daily_budget")
		if async {
			u.createMediaJob(alias, kind, routes[0])
		}
	})
	if replay != nil {
		if async {
			replay["task_id"] = r.id
		}
		return replay
	}
	r.captureLog(alias, nil, false)
	if async {
		copied := *r
		copied.c = nil
		copied.release = func() { <-copied.media }
		r.release = nil
		go func() {
			defer func() {
				copied.freeMedia()
				if recover() != nil {
					log.Print("media request requires reconciliation")
				}
			}()
			copied.execute(f, routes, true)
		}()
		r.c.Status(202)
		return gin.H{"task_id": r.id, "state": "running"}
	}
	return r.execute(f, routes, false)
}

// estimateCost uses the upstream rate snapshot. A nil result means that the
// amount is unknown and the reservation must remain in the budget.
func estimateCost(p Provider, res result, rejected bool) any {
	if rejected {
		return int64(0)
	} else if p.Lane == "pass" && p.Input == 0 && p.Output == 0 {
		// No per-unit allocation has been configured for the subscription.
		return nil
	} else if p.CostUnit == "tokens" && p.Kind != "chat" {
		usage := res.providerUsage
		i, hasIn := usage["prompt_tokens"]
		if !hasIn {
			i, hasIn = usage["input_tokens"]
		}
		o, hasOut := usage["completion_tokens"]
		if !hasOut {
			o, hasOut = usage["output_tokens"]
		}
		if hasIn && hasOut {
			return (i*p.Input + o*p.Output + 999) / 1000
		} else if total, ok := usage["total_tokens"]; ok && p.Input == p.Output {
			return (total*p.Input + 999) / 1000
		} else if hasIn && p.Output == 0 {
			return (i*p.Input + 999) / 1000
		} else if hasOut && p.Input == 0 {
			return (o*p.Output + 999) / 1000
		}
	} else if res.known {
		if res.cached+res.written > res.input {
			return nil
		}
		read, write := p.Input, p.Input
		if p.CacheRead != nil {
			read = *p.CacheRead
		}
		if p.CacheWrite != nil {
			write = *p.CacheWrite
		}
		return ((res.input-res.cached-res.written)*p.Input + res.cached*read + res.written*write + res.output*p.Output + 999) / 1000
	}
	return nil
}

func (r *request) recordAttempt(u *unit, p Provider, n int, res result, rejected bool) {
	var in, out, cached any
	if res.known {
		in, out, cached = res.input, res.output, res.cached
	}
	cost := estimateCost(p, res, rejected)
	usage := res.providerUsage
	if usage == nil {
		usage = map[string]int64{}
	}
	u.exec("update attempts set status=$4,input_units=$5,output_units=$6,cached_units=$7,cost=$8,provider_usage=$9,cache_write=$10 where app=$1 and id=$2 and n=$3", r.app, r.id, n, res.status, in, out, cached, cost, encoded(usage), res.written)

}

// Execution and upstream usage are independent. A successful response can
// lack metering, and a failed generation can still have incurred cost.
func (u *unit) finishRequest(res result, failed bool) string {
	state := "review"
	switch {
	case res.cancelled:
		state = "cancelled"
	case failed:
		state = "failed"
	case res.body != nil:
		state = "succeeded"
	case res.known:
		state = "failed"
	}
	tag, err := u.Exec(u.ctx, "update requests set state=$3,first_ms=coalesce($4,first_ms) where app=$1 and id=$2 and state='running'", u.app, u.id, state, u.firstMS)
	check(err)
	require(tag.RowsAffected() == 1, 409, "request_not_running")
	return state
}

func (r *request) execute(f Feature, routes []string, async bool) any {
	for i, id := range routes {
		p := r.configuration.providers[id]
		res := r.send(p)
		if p.Kind == "chat" && res.body != nil {
			r.firstToken()
		}
		if res.status == 429 {
			r.cooldown.Store(id, time.Now().Add(time.Minute))
		}
		if res.status == 401 || res.status == 403 || res.status == 402 {
			r.cooldown.Store(id, time.Now().Add(15*time.Minute))
		}
		rejected := res.status == 402 || res.status == 429 || res.status == 401 || res.status == 403 || res.status == 400
		retry := r.nativeBody == nil && rejected && res.status != 400 && i+1 < len(routes)
		if !retry || res.pending {
			r.freeMedia()
		}
		// Only bypass the application mutex if no budget or token check
		// can become less conservative. The trigger applies cost deltas in
		// the same transaction as the state transition, just before commit.
		cost, _ := estimateCost(p, res, rejected).(int64)
		if p.Kind == "chat" && !retry && !res.pending && cost <= p.Cap && r.caller.DailyTokens == 0 {
			r.transaction(func(u *unit) {
				u.finishRequest(res, rejected)
				r.recordAttempt(u, p, i+1, res, rejected)
			})
		} else {
			r.atomic(func(u *unit) {
				r.recordAttempt(u, p, i+1, res, rejected)
				if r.nativeBody != nil && json.Valid(res.raw) {
					u.exec("update media_jobs set native_result=$3 where app=$1 and id=$2", r.app, r.id, res.raw)
				}
				if res.pending {
					u.acceptMediaJob(p, id, res.vendorID)
					return
				}
				if retry {
					next := routes[i+1]
					retry = u.reserve(f, r.configuration.providers[next], next, i+2)
					if retry {
						if async {
							u.updateMediaProvider(next)
						}
						return
					}
				}
				state := u.finishRequest(res, rejected)
				if async {
					u.finishMediaJob(state, res)
				}
			})
		}
		if r.nativeBody != nil && len(res.raw) > 0 && r.c != nil {
			if !res.pending && json.Valid(res.raw) {
				r.captureLog(str(r.body["model"]), json.RawMessage(res.raw), true)
			}
			r.c.Data(res.status, res.contentType, res.raw)
			return nil
		}
		if res.pending {
			return nil
		}
		if retry {
			continue
		}
		r.freeMedia()
		if res.body != nil && p.Kind == "chat" {
			r.remember(id, p)
		}
		r.captureLog(str(r.body["model"]), res.body, true)
		if !async && res.terminal != "" && res.body != nil {
			r.streamHeaders()
			fmt.Fprint(r.c.Writer, res.terminal)
			r.c.Writer.Flush()
			return nil
		}
		if !async && r.c.Writer.Written() {
			if r.body["stream"] == true && res.body != nil {
				r.finishStream()
			}
			return nil
		}
		require(res.body != nil, 502, "upstream_failed")
		return res.body
	}
	return nil
}

func (r *request) freeMedia() {
	if r.release != nil && r.c == nil {
		r.release()
		r.release = nil
	}
}
