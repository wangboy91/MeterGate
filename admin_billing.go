package main

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// Quote uses the same rate table and rounding as settlement without creating a charge.
func (s *Server) adminQuote(c *gin.Context) {
	app, id := c.Param("app"), c.Param("id")
	currentAdmin(c).access(app)
	rt := s.state.Load()
	f, ok := rt.apps[app].Features[id]
	require(ok, 404, "unknown_feature")
	var in struct {
		Kind, Spec            string
		Input, Output, Cached int64
	}
	adminBody(c, &in)
	require(has([]string{"chat", "image", "video", "speech", "transcriptions", "business_event"}, in.Kind) && len(in.Spec) <= 40 && in.Input >= 0 && in.Input <= 1e9 && in.Output >= 0 && in.Output <= 1e9 && in.Cached >= 0 && in.Cached <= in.Input, 400, "invalid_quantity")
	b := billFor(f)
	milli := int64(0)
	if in.Kind == "business_event" {
		require(b.Order && in.Input > 0 && valid.MatchString(in.Spec), 400, "business_item_denied")
		found := false
		for _, rate := range b.Rates {
			if rate.Metric == "business_event" && rate.Spec == in.Spec {
				milli, found = rate.Milli*in.Input, true
				break
			}
		}
		require(found && milli <= 1e12, 400, "missing_rate")
	} else {
		if in.Kind == "image" || in.Kind == "video" {
			in.Spec = strings.ToLower(in.Spec)
		}
		b.validateSpec(in.Kind, in.Spec)
		var known bool
		milli, known = b.amount(in.Kind, in.Spec, result{input: in.Input, output: in.Output, cached: in.Cached, known: true})
		require(known, 400, "missing_rate")
	}
	points := ceilPoints(milli)
	if b.Order && !b.variable() {
		points = b.Price
	}
	c.JSON(200, gin.H{"currency": b.Currency, "mode": b.Mode, "order": b.Order, "budget": b.Price, "usage_milli": milli, "points": points, "revision": rt.revision})
}

func (s *Server) savePointType(c *gin.Context) {
	a := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	a.access(app)
	validID(id)
	var in versioned[PointType]
	adminBody(c, &in)
	rev := s.changeConfig(c.Request.Context(), a.Username, app, "point_type.save", id, in.Revision, func(doc *Config) {
		ap, ok := doc.Apps[app]
		require(ok, 404, "unknown_application")
		ap.PointTypes = pointTypes(ap)
		ap.PointTypes[id] = in.Value
		doc.Apps[app] = ap
	})
	c.JSON(200, gin.H{"revision": rev})
}
func (s *Server) reconcile(c *gin.Context) {
	actor := currentAdmin(c)
	actor.platform()
	app, id := c.Param("app"), c.Param("id")
	validID(id)
	var in struct {
		Delivered, Known      bool
		Input, Output, Cached int64
		Spec, Evidence        string
	}
	adminBody(c, &in)
	require(in.Evidence != "" && len(in.Evidence) <= 512 && in.Input >= 0 && in.Output >= 0 && in.Cached >= 0 && in.Cached <= in.Input && in.Input <= 1e9 && in.Output <= 1e9, 400, "invalid_reconciliation")
	var user, feature, kind string
	e := s.pool.QueryRow(c.Request.Context(), "select member,feature,modality from operations where app=$1 and id=$2 and kind='call' and state='review'", app, id).Scan(&user, &feature, &kind)
	require(e == nil, 409, "not_reconcilable")
	r := &request{Server: s, configuration: s.state.Load(), app: app, user: user, id: id, feature: feature, body: map[string]any{}}
	var state string
	r.atomic(func(u *unit) {
		var raw []byte
		var current string
		var held int64
		check(u.row("select state,billing,points from operations where app=$1 and id=$2", app, id).Scan(&current, &raw, &held))
		require(current == "review", 409, "not_reconcilable")
		b := decodeBilling(raw, held)
		res := result{status: 200, known: in.Known, input: in.Input, output: in.Output, cached: in.Cached, spec: in.Spec}
		if in.Delivered {
			require(!b.variable() || in.Known, 400, "usage_required")
			res.body = gin.H{"confirmed": true}
		}
		if in.Known {
			u.exec(`update attempts set input_units=$3,output_units=$4,cached_units=$5,cost=case when cost_unit='tokens' and protocol not in ('openai-chat','openai-responses','anthropic','gemini') then cost else ($3*input_rate+$4*output_rate+999)/1000 end where app=$1 and id=$2 and n=(select max(n) from attempts where app=$1 and id=$2)`, app, id, in.Input, in.Output, in.Cached)
		}
		if !in.Delivered {
			u.mark(id, "released", 0)
			state = "released"
		} else {
			state = r.settleResult(u, b, kind, res, false)
		}
		if state == "released" {
			u.exec("update media_jobs set state='failed',credential_cipher='',credential_env='' where app=$1 and id=$2", app, id)
		}
		if state == "paid" || state == "done" {
			u.exec("update media_jobs set state='succeeded',credential_cipher='',credential_env='' where app=$1 and id=$2", app, id)
		}
		u.exec("insert into usage_reconciliations(app,id,actor,delivered,known,input_units,output_units,cached_units,evidence) values($1,$2,$3,$4,$5,$6,$7,$8,$9)", app, id, actor.Username, in.Delivered, in.Known, in.Input, in.Output, in.Cached, in.Evidence)
		u.exec("insert into config_audit(actor,app,action,target) values($1,$2,'request.reconcile',$3)", actor.Username, app, id)
	})
	c.JSON(200, gin.H{"id": id, "state": state})
}

func (s *Server) reconcileCost(c *gin.Context) {
	actor := currentAdmin(c)
	actor.platform()
	app, id := c.Param("app"), c.Param("id")
	var in struct {
		Attempt  int
		Cost     int64
		Evidence string
	}
	adminBody(c, &in)
	require(in.Attempt > 0 && in.Cost >= 0 && in.Cost <= 1e12 && in.Evidence != "" && len(in.Evidence) <= 512, 400, "invalid_cost_reconciliation")
	r := &request{Server: s, configuration: s.state.Load(), app: app, id: id, c: c, adminActor: actor.Username}
	r.atomic(func(u *unit) {
		tag, e := u.Exec(u.ctx, `update attempts a set confirmed_cost=$4 from operations o where a.app=$1 and a.id=$2 and a.n=$3 and o.app=a.app and o.id=a.id and o.state not in ('held','sent')`, app, id, in.Attempt, in.Cost)
		check(e)
		require(tag.RowsAffected() == 1, 409, "attempt_not_terminal")
		u.exec("insert into cost_reconciliations(app,id,n,actor,amount,evidence) values($1,$2,$3,$4,$5,$6)", app, id, in.Attempt, actor.Username, in.Cost, in.Evidence)
		u.adminAudit("cost.reconcile", id)
	})
	c.JSON(200, gin.H{"id": id, "confirmed_cost": in.Cost})
}
