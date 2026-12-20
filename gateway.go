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
	check(u.row(`select coalesce(sum(coalesce(cost,reserved)),0),
 coalesce(sum(coalesce(cost,reserved)) filter(where member=$2),0),
 coalesce(sum(coalesce(cost,reserved)) filter(where feature=$3),0)
 from attempts join operations using(app,id) where app=$1 and attempts.created>=date_trunc('day',now(),'UTC')`, u.app, u.user, u.feature).Scan(&app, &user, &feature))
	if !within(app, p.Cap, a.Daily) || !within(feature, p.Cap, f.Daily) || !within(user, p.Cap, a.UserDaily) {
		return false
	}
	u.exec("insert into attempts(app,id,n,provider,model,lane,reserved) values($1,$2,$3,$4,$5,$6,$7)", u.app, u.id, n, id, p.Model, p.Lane, p.Cap)
	u.exec("update operations set state='sent' where app=$1 and id=$2", u.app, u.id)
	return true
}
func (u *unit) admit(f Feature, parent string, price int64) {
	a := u.configuration.apps[u.app]
	var total, member, feature int
	check(u.row("select count(*),count(*) filter(where member=$2),count(*) filter(where feature=$3) from operations where app=$1 and state='sent'", u.app, u.user, u.feature).Scan(&total, &member, &feature))
	require(total < a.Limit && member < a.UserLimit && feature < f.Limit, 429, "busy")
	if f.Order {
		var ok bool
		check(u.row("select exists(select 1 from operations where app=$1 and member=$2 and id=$3 and kind='order' and feature=$4 and state='held')", u.app, u.user, parent, u.feature).Scan(&ok))
		require(ok, 409, "order_required")
	} else {
		require(parent == "", 400, "unexpected_order")
		u.hold(price)
	}
}

type result struct {
	status        int
	body          gin.H
	input, output int64
	known         bool
}

func (r *request) send(p Provider) result {
	if p.Kind != "chat" {
		return r.sendAudio(p)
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
			In  *int64 `json:"prompt_tokens"`
			Out *int64 `json:"completion_tokens"`
		}
	}
	if json.Unmarshal(raw, &data) != nil || len(data.Choices) == 0 {
		return res
	}
	if v := data.Usage; v != nil && v.In != nil && v.Out != nil && *v.In >= 0 && *v.Out >= 0 && *v.In <= 1e9 && *v.Out <= 1e9 {
		res.input, res.output, res.known = *v.In, *v.Out, true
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
			case "messages", "model", "order_id", "response_format", "temperature", "max_tokens":
			case "stream":
				require(v == false, 400, "stream_unsupported")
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
		if p.Model != "REPLACE_WITH_ALLOWED_MODEL" && p.Kind == kind && (kind != "speech" || p.Voices[str(r.body["voice"])] != "") && p.secret != "" {
			routes = append(routes, id)
			if len(routes) == 2 {
				break
			}
		}
	}

	price := f.Price
	if f.Order {
		price = 0
	}
	var replay gin.H
	r.atomic(func(u *unit) {
		if replay = u.create("call", parent, price, kind); replay != nil {
			return
		}
		u.exec("update operations set modality=$3 where app=$1 and id=$2", r.app, r.id, kind)
		require(len(routes) > 0, 403, "route_unavailable")
		u.admit(f, parent, price)
		require(u.reserve(f, r.configuration.providers[routes[0]], routes[0], 1), 429, "daily_budget")
	})
	if replay != nil {
		if async {
			replay["task_id"] = r.id
		}
		return replay
	}
	r.captureLog(alias, nil, false)
	if async {
		copy := *r
		copy.c = nil
		r.release = nil
		go func() {
			defer func() {
				<-copy.media
				if recover() != nil {
					log.Print("media request requires reconciliation")
				}
			}()
			copy.execute(f, price, routes)
		}()
		r.c.Status(202)
		return gin.H{"task_id": r.id, "state": "sent"}
	}
	return r.execute(f, price, routes)
}
func (r *request) execute(f Feature, price int64, routes []string) any {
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
		retry := rejected && p.Kind == "chat" && res.status != 400 && i+1 < len(routes)
		r.atomic(func(u *unit) {
			var in, out, cost any
			if res.known {
				in, out = res.input, res.output
				cost = (res.input*p.Input + res.output*p.Output + 999) / 1000
			} else if rejected {
				cost = int64(0)
			}
			u.exec("update attempts set status=$4,input_units=$5,output_units=$6,cost=$7 where app=$1 and id=$2 and n=$3", r.app, r.id, i+1, res.status, in, out, cost)
			if retry {
				next := routes[i+1]
				retry = u.reserve(f, r.configuration.providers[next], next, i+2)
				if retry {
					return
				}
			}
			state := "review"
			if rejected || (res.known && res.body == nil) {
				state = "released"
			} else if res.body != nil && (res.known || f.PerK == 0) {
				if f.Order {
					state = "done"
				} else {
					due := price
					if f.PerK > 0 {
						due = ((res.input+res.output)*f.PerK + 999) / 1000
					}
					if due <= price {
						// Shrink holds in the original expiry order, including expired grants.
						u.exec(`with ranks as(select a.source,coalesce(sum(qty) over(order by g.expires nulls last,g.source rows between unbounded preceding and 1 preceding),0) prior_qty from allocations a join grants g using(app,source) where a.app=$1 and id=$2)
 update allocations a set qty=least(qty,$3::bigint-r.prior_qty) from ranks r where app=$1 and id=$2 and a.source=r.source and r.prior_qty<$3 and r.prior_qty+qty>$3`, r.app, r.id, due)
						u.exec(`delete from allocations where app=$1 and id=$2 and source in(select source from(select source,sum(qty) over(order by expires nulls last,source) running from allocations join grants using(app,source) where app=$1 and id=$2) x where running>$3::bigint)`, r.app, r.id, due)
						state = "paid"
						price = due
					}
				}
			}
			u.mark(r.id, state, price)
		})
		if retry {
			continue
		}
		r.captureLog(str(r.body["model"]), res.body, true)
		require(res.body != nil, 502, "upstream_failed")
		return res.body
	}
	return nil
}
