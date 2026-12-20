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
	u.exec("insert into operations(app,id,member,feature,kind,digest,state,parent,points) values($1,$2,$3,$4,$5,$6,'held',$7,$8)", u.app, u.id, u.user, u.feature, kind, digest, parent, price)
	return nil
}
func (u *unit) mark(id, state string, n int64) {
	u.exec("update operations set state=$3,points=$4 where app=$1 and id=$2", u.app, id, state, n)
	u.exec("insert into events(app,member,id,event,points) values($1,$2,$3,$4,$5)", u.app, u.user, id, state, n)
}
func (u *unit) hold(n int64) {
	left := n
	for _, l := range u.lots() {
		q := min(left, l.Available)
		if q <= 0 {
			continue
		}
		u.exec("insert into allocations values($1,$2,$3,$4)", u.app, u.id, l.Source, q)
		left -= q
	}
	require(left == 0, 402, "insufficient_points")
	u.mark(u.id, "held", n)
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
			u.exec("insert into grants(app,member,source,amount,expires) values($1,$2,$3,$4,$5)", r.app, r.user, r.id, n, expiry)
		case "/v1/reversals":
			e := u.row("update grants set reversed=true where app=$1 and member=$2 and source=$3 and not reversed and not exists(select 1 from allocations a join operations o using(app,id) where a.app=$1 and a.source=$3 and o.state in ('held','paid','sent','review')) returning amount", r.app, r.user, ref).Scan(&n)
			require(e == nil, 409, "source_unavailable")
		case "/v1/refunds":
			e := u.row("update operations set state='refunded' where app=$1 and member=$2 and id=$3 and state='paid' and parent='' returning points", r.app, r.user, ref).Scan(&n)
			require(e == nil, 409, "not_refundable")
			u.mark(ref, "refunded", n)
		}
		u.mark(r.id, "recorded", n)
		if r.adminActor != "" {
			u.exec("insert into config_audit(actor,app,action,target) values($1,$2,$3,$4)", r.adminActor, r.app, kind, r.id)
		}
		out = gin.H{"state": "recorded", "id": r.id, "points": n}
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
	var out gin.H
	r.atomic(func(u *unit) {
		if out = u.create("order", "", f.Price); out != nil {
			return
		}
		u.exec("update operations set required=$3 where app=$1 and id=$2", r.app, r.id, append([]string{}, f.Required...))
		u.hold(f.Price)
		out = gin.H{"id": r.id, "state": "held", "points": f.Price}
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
		var n int64
		var needed []string
		e := u.row("select points, required from operations where app=$1 and member=$2 and id=$3 and feature=$4 and kind='order' and state='held'", r.app, r.user, id, r.feature).Scan(&n, &needed)
		require(e == nil, 409, "order_closed")
		var active, done int
		check(u.row("select count(*) filter(where state in ('held','sent','review')),count(*) filter(where state='done') from operations where app=$1 and parent=$2 and kind='call'", r.app, id).Scan(&active, &done))
		require(active == 0 && (!deliver || done > 0), 409, "not_ready")
		state := "released"
		if deliver {
			for _, kind := range needed {
				var found bool
				check(u.row("select exists(select 1 from operations where app=$1 and parent=$2 and state='done' and modality=$3)", r.app, id, kind).Scan(&found))
				require(found, 409, "missing_step")
			}
			state = "paid"
		}
		u.mark(id, state, n)
		u.exec("update operations set state=$3,points=$4 where app=$1 and id=$2", r.app, r.id, state, n)
		out = gin.H{"id": r.id, "state": state, "points": n}
	})
	return out
}
