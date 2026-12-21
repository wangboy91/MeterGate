package main

import (
	"crypto/sha256"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"time"
)

func (u *unit) create(kind, parent string, price int64, extra ...string) gin.H {
	digest := fmt.Sprintf("%x", sha256.Sum256(encoded([]any{u.user, u.feature, kind, extra, u.body})))
	var old, state string
	var amount int64
	e := u.row("select digest,state,points from operations where app=$1 and id=$2", u.app, u.id).Scan(&old, &state, &amount)
	if e == nil {
		require(old == digest, 409, "id_conflict")
		return gin.H{"id": u.id, "state": state, "points": amount, "replay": true}
	}
	if e != pgx.ErrNoRows {
		check(e)
	}
	u.exec("insert into operations(app,id,member,feature,kind,digest,state,parent,points,access_key_id) values($1,$2,$3,$4,$5,$6,'held',$7,$8,$9)", u.app, u.id, u.user, u.feature, kind, digest, parent, price, u.caller.keyID)
	return nil
}
func (u *unit) mark(id, state string, n int64) {
	u.exec("update operations set state=$3,points=$4 where app=$1 and id=$2", u.app, id, state, n)
	u.exec("insert into events(app,member,id,event,points,currency) select app,member,id,$3,$4,currency from operations where app=$1 and id=$2 on conflict(app,id,event) do nothing", u.app, id, state, n)
}
func (r *request) finance() any {
	return r.financeAction(r.c.FullPath())
}
func (r *request) financeAction(kind string) any {
	ref := str(r.body["reference"])
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create(kind, ref, 0); out != nil {
			return
		}
		var n int64
		currency := currencyOf(r.body)
		switch kind {
		case "/v1/grants":
			n = integer(r.body["amount"])
			require(n > 0, 400, "empty_grant")
			var expiry any
			if raw, ok := r.body["expires_at"]; ok {
				t, e := time.Parse(time.RFC3339, str(raw))
				require(e == nil && t.After(time.Now()), 400, "invalid_expiry")
				expiry = t
			}
			require(!u.typeFor(currency).Disabled, 400, "point_type_disabled")
			u.exec("insert into grants(app,member,source,amount,expires,currency) values($1,$2,$3,$4,$5,$6)", r.app, r.user, r.id, n, expiry, currency)
			u.fundCredit(currency, r.id, n)
		case "/v1/reversals":
			e := u.row("update grants set reversed=true where app=$1 and member=$2 and source=$3 and not reversed and not exists(select 1 from allocations a join operations o using(app,id) where a.app=$1 and a.source=$3 and o.state in ('held','paid','sent','review')) returning amount,currency", r.app, r.user, ref).Scan(&n, &currency)
			require(e == nil, 409, "source_unavailable")
		case "/v1/refunds":
			e := u.row("update operations set state='refunded' where app=$1 and member=$2 and id=$3 and state='paid' and parent='' returning points,currency", r.app, r.user, ref).Scan(&n, &currency)
			require(e == nil, 409, "not_refundable")
			u.mark(ref, "refunded", n)
		}
		if supplied := str(r.body["currency"]); supplied != "" {
			require(supplied == currency, 400, "currency_mismatch")
		}
		u.exec("update operations set currency=$3 where app=$1 and id=$2", r.app, r.id, currency)
		u.mark(r.id, "recorded", n)
		if r.adminActor != "" {
			u.exec("insert into config_audit(actor,app,action,target) values($1,$2,$3,$4)", r.adminActor, r.app, kind, r.id)
		}
		out = gin.H{"state": "recorded", "id": r.id, "points": n, "currency": currency}
	})
	return out
}
func (r *request) plan() Feature {
	f, ok := r.configuration.apps[r.app].Features[r.feature]
	require(ok && !f.Disabled && (len(r.caller.features) == 0 || has(r.caller.features, r.feature)), 403, "feature_denied")
	return f
}

func (r *request) startOrder() any {
	f := r.plan()
	require(f.Order, 400, "not_order_feature")
	b := billFor(f)
	budget := b.Price
	if value, ok := r.body["budget"]; ok {
		require(b.variable(), 400, "fixed_price_order")
		budget = integer(value)
		require(budget > 0, 400, "invalid_budget")
	}
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("order", "", budget); out != nil {
			return
		}
		require(!u.typeFor(b.Currency).Disabled, 400, "point_type_disabled")
		u.pin(r.id, "", b)
		u.exec("update operations set required=$3 where app=$1 and id=$2", r.app, r.id, append([]string{}, b.Required...))
		u.hold(b, budget)
		u.adminAudit("order.start", r.id)
		out = gin.H{"id": r.id, "state": "held", "points": budget, "currency": b.Currency, "mode": b.Mode}
	})
	return out
}
func (u *unit) order(id string) (billing, int64, string) {
	var raw []byte
	var n int64
	var state string
	e := u.row("select billing,points,state from operations where app=$1 and member=$2 and id=$3 and feature=$4 and kind='order'", u.app, u.user, id, u.feature).Scan(&raw, &n, &state)
	require(e == nil, 404, "order_not_found")
	b := decodeBilling(raw, n)
	b.Order = true
	return b, n, state
}
func (r *request) increaseOrder() any {
	require(len(r.caller.features) == 0 || has(r.caller.features, r.feature), 403, "feature_denied")
	id := str(r.body["order_id"])
	extra := integer(r.body["amount"])
	require(extra > 0, 400, "invalid_budget")
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("budget", id, 0); out != nil {
			return
		}
		b, n, state := u.order(id)
		require(state == "held" && b.variable(), 409, "order_budget_unavailable")
		require(u.resize(id, b, n+extra), 402, "insufficient_points")
		u.exec("update operations set points=$3 where app=$1 and id=$2", r.app, id, n+extra)
		u.pin(r.id, "", b)
		u.mark(r.id, "recorded", extra)
		u.adminAudit("order.budget", id)
		out = gin.H{"id": id, "points": n + extra, "state": "held", "currency": b.Currency}
	})
	return out
}
func (r *request) finishOrder() any {
	require(len(r.caller.features) == 0 || has(r.caller.features, r.feature), 403, "feature_denied")
	id := str(r.body["order_id"])
	deliver, ok := r.body["delivered"].(bool)
	require(ok, 400, "missing_delivery")
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("finish", id, 0); out != nil {
			return
		}
		b, budget, state := u.order(id)
		require(state == "held", 409, "order_closed")
		var active, done int
		var used int64
		var needed []string
		check(u.row("select required from operations where app=$1 and id=$2", r.app, id).Scan(&needed))
		check(u.row("select count(*) filter(where state in ('held','sent','review')),count(*) filter(where state='done'),coalesce(sum(usage_milli) filter(where state='done'),0)::bigint from operations where app=$1 and parent=$2 and kind='call'", r.app, id).Scan(&active, &done, &used))
		require(active == 0 && (!deliver || done > 0), 409, "not_ready")
		state = "released"
		due := int64(0)
		if deliver {
			for _, kind := range needed {
				var found bool
				check(u.row("select exists(select 1 from operations where app=$1 and parent=$2 and state='done' and modality=$3)", r.app, id, kind).Scan(&found))
				require(found, 409, "missing_step")
			}
			due = b.Price
			if b.variable() {
				due = ceilPoints(used)
			}
			state = u.complete(id, b, due)
		} else {
			u.mark(id, "released", 0)
		}
		u.pin(r.id, "", b)
		u.exec("update operations set state=$3,points=$4,due=$4 where app=$1 and id=$2", r.app, r.id, state, due)
		u.adminAudit("order.finish", id)
		out = gin.H{"id": r.id, "order_id": id, "state": state, "points": due, "budget": budget, "currency": b.Currency}
	})
	return out
}
func (r *request) settlements() any {
	id := str(r.body["reference"])
	validID(id)
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("settlement", id, 0); out != nil {
			return
		}
		var raw []byte
		var held int64
		var due *int64
		var currency string
		e := u.row("select billing,points,due,currency from operations where app=$1 and member=$2 and id=$3 and state='review' and parent=''", r.app, r.user, id).Scan(&raw, &held, &due, &currency)
		require(e == nil && due != nil, 409, "not_settleable")
		b := decodeBilling(raw, held)
		b.Currency = currency
		if supplied := str(r.body["currency"]); supplied != "" {
			require(supplied == currency, 400, "currency_mismatch")
		}
		require(u.resize(id, b, *due), 402, "insufficient_points")
		u.mark(id, "paid", *due)
		u.exec("update media_jobs set state='succeeded' where app=$1 and id=$2 and state='billing_review'", r.app, id)
		u.pin(r.id, "", b)
		u.mark(r.id, "recorded", *due)
		out = gin.H{"id": id, "state": "paid", "points": *due, "currency": currency}
	})
	return out
}
func (r *request) orderDetail() any {
	id := r.c.Param("id")
	validID(id)
	var out gin.H
	r.atomic(func(u *unit) {
		var feature, state, currency, mode string
		var points int64
		var due *int64
		e := u.row("select feature,state,currency,debit_mode,points,due from operations where app=$1 and member=$2 and id=$3 and kind='order'", r.app, r.user, id).Scan(&feature, &state, &currency, &mode, &points, &due)
		require(e == nil, 404, "order_not_found")
		require(len(r.caller.features) == 0 || has(r.caller.features, feature), 403, "feature_denied")
		rows, e := u.Query(u.ctx, "select id,modality,state,usage_milli,alias from operations where app=$1 and parent=$2 and kind='call' order by created,id limit 100", r.app, id)
		check(e)
		defer rows.Close()
		out = gin.H{"id": id, "state": state, "currency": currency, "mode": mode, "points": points, "due": due, "children": tableRows(rows, []string{"id", "kind", "state", "usage_milli", "alias"})}
	})
	return out
}

func (u *unit) adminAudit(action, target string) {
	if u.adminActor != "" {
		u.exec("insert into config_audit(actor,app,action,target) values($1,$2,$3,$4)", u.adminActor, u.app, action, target)
	}
}

func (r *request) businessItem() any {
	f := r.plan()
	require(f.Order, 400, "not_order_feature")
	parent, code := str(r.body["order_id"]), str(r.body["code"])
	validID(parent)
	validID(code)
	count := integer(r.body["quantity"])
	require(count > 0, 400, "invalid_quantity")
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("call", parent, 0, "business_event"); out != nil {
			return
		}
		b, _, state := u.order(parent)
		require(state == "held" && b.variable(), 409, "order_required")
		var rate int64
		found := false
		for _, v := range b.Rates {
			if v.Metric == "business_event" && v.Spec == code {
				rate = v.Milli
				found = true
				break
			}
		}
		require(found, 403, "business_item_denied")
		milli := count * rate
		require(milli <= 1e12, 400, "invalid_points")
		u.pin(r.id, code, b)
		u.exec("update operations set modality='business_event',expected_milli=$3,usage_milli=$3 where app=$1 and id=$2", r.app, r.id, milli)
		u.admit(f, b, parent, 0, milli)
		u.mark(r.id, "done", 0)
		out = gin.H{"id": r.id, "state": "done", "usage_milli": milli, "currency": b.Currency}
	})
	return out
}
