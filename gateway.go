package main

import (
	"bytes"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net/http"
	"time"
)

func within(current, extra, limit int64) bool { return limit > 0 && current <= limit-extra }
func (u *unit) reserve(f Feature, p Provider, id string, n int) bool {
	a := u.configuration.apps[u.app]
	var app, user, feature int64
	check(u.row(`select coalesce(sum(coalesce(confirmed_cost,cost,reserved)),0),
 coalesce(sum(coalesce(confirmed_cost,cost,reserved)) filter(where member=$2),0),
 coalesce(sum(coalesce(confirmed_cost,cost,reserved)) filter(where feature=$3),0)
 from attempts join operations using(app,id) where app=$1 and attempts.created>=date_trunc('day',now(),'UTC')`, u.app, u.user, u.feature).Scan(&app, &user, &feature))
	if !within(app, p.Cap, a.Daily) || !within(feature, p.Cap, f.Daily) || !within(user, p.Cap, a.UserDaily) {
		return false
	}
	u.exec("insert into attempts(app,id,n,provider,model,lane,reserved,input_rate,output_rate,protocol,supplier,cost_unit) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)", u.app, u.id, n, id, p.Model, p.Lane, p.Cap, p.Input, p.Output, p.Protocol, p.Supplier, p.CostUnit)
	u.exec("update operations set state='sent' where app=$1 and id=$2", u.app, u.id)
	return true
}
func (u *unit) admit(f Feature, b billing, parent string, price, expected int64) {
	a := u.configuration.apps[u.app]
	var total, member, feature int
	check(u.row("select count(*),count(*) filter(where member=$2),count(*) filter(where feature=$3) from operations where app=$1 and state='sent'", u.app, u.user, u.feature).Scan(&total, &member, &feature))
	require(total < a.Limit && member < a.UserLimit && feature < f.Limit, 429, "busy")
	if b.Order {
		_, budget, state := u.order(parent)
		require(state == "held", 409, "order_required")
		if b.variable() {
			var used int64
			check(u.row("select coalesce(sum(case when state='done' then coalesce(usage_milli,0) else expected_milli end),0)::bigint from operations where app=$1 and parent=$2 and kind='call' and state in ('held','sent','review','done') and id<>$3", u.app, parent, u.id).Scan(&used))
			require(used+expected <= budget*1000, 402, "order_budget")
		}
	} else {
		require(parent == "", 400, "unexpected_order")
		if b.Mode != "meter" {
			require(!u.typeFor(b.Currency).Disabled, 400, "point_type_disabled")
			u.hold(b, price)
		}
	}
}

type result struct {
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
	req, e := http.NewRequestWithContext(r.c.Request.Context(), "POST", p.URL, bytes.NewReader(encoded(payload)))
	check(e)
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
	var data struct {
		Choices []json.RawMessage
		Usage   *struct {
			In      *int64 `json:"prompt_tokens"`
			Out     *int64 `json:"completion_tokens"`
			Details struct {
				Cached int64 `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		}
	}
	if json.Unmarshal(raw, &data) != nil || len(data.Choices) == 0 {
		return res
	}
	if v := data.Usage; v != nil && v.In != nil && v.Out != nil && *v.In >= 0 && *v.Out >= 0 && *v.In <= 1e9 && *v.Out <= 1e9 {
		res.input, res.output, res.known = *v.In, *v.Out, true
		res.cached = max(0, min(v.Details.Cached, res.input))
	}
	var first struct {
		Message *struct {
			Content *string
		}
	}
	if json.Unmarshal(data.Choices[0], &first) != nil || first.Message == nil || first.Message.Content == nil || *first.Message.Content == "" {
		return res
	}
	if format, ok := r.body["response_format"].(map[string]any); ok && str(format["type"]) != "text" && !json.Valid([]byte(*first.Message.Content)) {
		return res
	}
	res.body = gin.H{"choices": data.Choices, "object": "chat.completion", "id": r.id, "model": r.body["model"]}
	if res.known {
		res.body["usage"] = gin.H{"prompt_tokens": res.input, "completion_tokens": res.output, "total_tokens": res.input + res.output}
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
	alias := str(r.body["model"])
	parent := str(r.body["order_id"])
	kind := "chat"
	return r.dispatch(f, alias, parent, kind, false)
}
func (r *request) dispatch(f Feature, alias, parent, kind string, async bool) any {
	if !async {
		msgs, ok := r.body["messages"].([]any)
		require(ok && len(msgs) > 0, 400, "missing_messages")
		for k, v := range r.body {
			switch k {
			case "messages", "model", "order_id", "response_format", "temperature", "max_tokens", "max_points", "stream_options":
			case "stream":
				_, ok := v.(bool)
				require(ok, 400, "invalid_stream")
			default:
				panic(problem{400, "unsupported_field"})
			}
		}
	}
	require(len(r.caller.aliases) == 0 || has(r.caller.aliases, alias), 403, "alias_denied")
	var routes []string
	for _, id := range f.Routes[alias] {
		p := r.configuration.providers[id]
		if until, ok := r.cooldown.Load(id); ok && time.Now().Before(until.(time.Time)) {
			continue
		}
		if p.Protocol == "anthropic" {
			if format, ok := r.body["response_format"].(map[string]any); ok && str(format["type"]) != "text" {
				continue
			}
		}
		if p.Model != "REPLACE_WITH_ALLOWED_MODEL" && p.Kind == kind && p.secret != "" && r.supportsMedia(p) {
			routes = append(routes, id)
			if len(routes) == 2 {
				break
			}
		}
	}
	b := billFor(f)
	price := b.Price
	var replay gin.H
	r.atomic(func(u *unit) {
		if replay = u.create("call", parent, price, kind); replay != nil {
			return
		}
		if f.Order {
			var state string
			b, _, state = u.order(parent)
			require(state == "held", 409, "order_required")
			price = 0
		}
		if b.Mode == "meter" {
			price = 0
		}
		b.validateSpec(kind, specOf(kind, r.body))
		u.pin(r.id, alias, b)
		expected := r.expectedMilli(b, kind)
		u.exec("update operations set modality=$3,points=$4,expected_milli=$5 where app=$1 and id=$2", r.app, r.id, kind, price, expected)
		require(len(routes) > 0, 403, "route_unavailable")
		u.admit(f, b, parent, price, expected)
		require(u.reserve(f, r.configuration.providers[routes[0]], routes[0], 1), 429, "daily_budget")
		if async {
			u.createMediaJob(alias, kind, routes[0], b)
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
			copied.execute(f, b, routes, true)
		}()
		r.c.Status(202)
		return gin.H{"task_id": r.id, "state": "sent"}
	}
	return r.execute(f, b, routes, false)
}
func (r *request) expectedMilli(b billing, kind string) int64 {
	if !b.variable() {
		return 0
	}
	if v, ok := r.body["max_points"]; ok {
		return integer(v) * 1000
	}
	var res result
	res.known = true
	switch kind {
	case "chat":
		res.input = int64(len(encoded(r.body["messages"])))
		res.output = 1024
		if v, ok := r.body["max_tokens"]; ok {
			res.output = integer(v)
		}
	case "image":
		res.input = integer(r.body["count"])
	case "video":
		res.input = integer(r.body["duration_seconds"])
	case "speech":
		res.input = int64(len([]rune(str(r.body["input"]))))
	case "transcriptions":
		res.input = seconds(r.body["audio"].([]byte))
	}
	n, ok := b.amount(kind, specOf(kind, r.body), res)
	require(ok, 400, "missing_rate")
	return n
}
func (r *request) recordAttempt(u *unit, p Provider, n int, res result, rejected bool) {
	var in, out, cached, cost any
	if res.known {
		in, out, cached = res.input, res.output, res.cached
	}
	if rejected {
		cost = int64(0)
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
			cost = (i*p.Input + o*p.Output + 999) / 1000
		} else if total, ok := usage["total_tokens"]; ok && p.Input == p.Output {
			cost = (total*p.Input + 999) / 1000
		} else if hasOut && p.Input == 0 {
			cost = (o*p.Output + 999) / 1000
		}
	} else if res.known {
		cost = (res.input*p.Input + res.output*p.Output + 999) / 1000
	}
	usage := res.providerUsage
	if usage == nil {
		usage = map[string]int64{}
	}
	u.exec("update attempts set status=$4,input_units=$5,output_units=$6,cached_units=$7,cost=$8,provider_usage=$9 where app=$1 and id=$2 and n=$3", r.app, r.id, n, res.status, in, out, cached, cost, encoded(usage))
}
func (r *request) settleResult(u *unit, b billing, kind string, res result, rejected bool) string {
	if rejected || (res.known && res.body == nil) {
		u.mark(r.id, "released", 0)
		return "released"
	}
	if res.body == nil {
		var held int64
		check(u.row("select points from operations where app=$1 and id=$2", r.app, r.id).Scan(&held))
		u.mark(r.id, "review", held)
		return "review"
	}
	spec := res.spec
	if spec == "" {
		spec = specOf(kind, r.body)
	}
	milli, ok := b.amount(kind, spec, res)
	if !ok {
		var held int64
		check(u.row("select points from operations where app=$1 and id=$2", r.app, r.id).Scan(&held))
		u.mark(r.id, "review", held)
		return "review"
	}
	u.exec("update operations set usage_milli=$3 where app=$1 and id=$2", r.app, r.id, milli)
	if b.Order || b.Mode == "meter" {
		u.mark(r.id, "done", 0)
		return "done"
	}
	return u.complete(r.id, b, ceilPoints(milli))
}
func (r *request) execute(f Feature, b billing, routes []string, async bool) any {
	for i, id := range routes {
		p := r.configuration.providers[id]
		res := r.send(p)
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
		var billingState string
		var charged int64
		var due *int64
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
			billingState = r.settleResult(u, b, p.Kind, res, rejected)
			check(u.row("select points,due from operations where app=$1 and id=$2", r.app, r.id).Scan(&charged, &due))
			if async {
				u.finishMediaJob(billingState, res)
			}
		})
		if r.nativeBody != nil && len(res.raw) > 0 && r.c != nil {
			if !res.pending && json.Valid(res.raw) {
				r.captureLog(str(r.body["model"]), json.RawMessage(res.raw), true)
			}
			if billingState != "" {
				r.c.Header("X-MeterGate-Billing-State", billingState)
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
		r.captureLog(str(r.body["model"]), res.body, true)
		if !async && r.c.Writer.Written() {
			if r.body["stream"] == true && res.body != nil {
				r.finishStream(gin.H{"state": billingState, "currency": b.Currency, "points": charged, "due": due})
			}
			return nil
		}
		if res.body != nil && !async {
			res.body["metergate"] = gin.H{"state": billingState, "currency": b.Currency, "points": charged, "due": due}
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
