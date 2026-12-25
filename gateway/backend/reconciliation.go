package main

import (
	"github.com/gin-gonic/gin"
)

func (u *unit) adminAudit(action, target string) {
	if u.adminActor != "" {
		u.exec("insert into config_audit(actor,app,action,target) values($1,$2,$3,$4)", u.adminActor, u.app, action, target)
	}
}

func (s *Server) reconcile(c *gin.Context) {
	actor := currentAdmin(c)
	actor.platform()
	app, id := c.Param("app"), c.Param("id")
	validID(id)
	var in struct {
		Succeeded, Known      bool
		Input, Output, Cached int64
		Evidence              string
	}
	adminBody(c, &in)
	require(in.Evidence != "" && len(in.Evidence) <= 512 && in.Input >= 0 && in.Output >= 0 && in.Cached >= 0 && in.Cached <= in.Input && in.Input <= 1e9 && in.Output <= 1e9, 400, "invalid_reconciliation")
	r := &request{Server: s, configuration: s.state.Load(), app: app, id: id, adminActor: actor.Username}
	var state string
	r.atomic(func(u *unit) {
		var modality string
		err := u.row("select state,modality from requests where app=$1 and id=$2 and state<>'running' for update", app, id).Scan(&state, &modality)
		require(err == nil && (state == "review" || in.Known), 409, "not_reconcilable")
		require(modality == "chat" || (in.Output == 0 && in.Cached == 0), 400, "invalid_units")
		if state == "review" {
			state = "failed"
			if in.Succeeded {
				state = "succeeded"
			}
			u.exec("update requests set state=$3 where app=$1 and id=$2", app, id, state)
			u.exec("update media_jobs set state=$3,credential_cipher='',credential_env='' where app=$1 and id=$2", app, id, state)
		}
		if in.Known {
			// Use the final attempt's frozen rates even if the model was later changed.
			p := Provider{Kind: modality}
			res := result{known: true, input: in.Input, output: in.Output, cached: in.Cached}
			var n int
			check(u.row(`select n,lane,cost_unit,input_rate,output_rate,cache_read_rate,cache_write_rate,
                coalesce(cache_write,0),provider_usage,status from attempts where app=$1 and id=$2
                order by n desc limit 1 for update`, app, id).Scan(&n, &p.Lane, &p.CostUnit, &p.Input, &p.Output,
				&p.CacheRead, &p.CacheWrite, &res.written, &res.providerUsage, &res.status))
			require(res.cached+res.written <= res.input, 400, "invalid_units")
			u.exec(`update attempts set input_units=$4,output_units=$5,cached_units=$6,cost=$7
                where app=$1 and id=$2 and n=$3`, app, id, n, in.Input, in.Output, in.Cached, estimateCost(p, res, false))
		}
		u.exec("insert into usage_reconciliations(app,id,actor,succeeded,known,input_units,output_units,cached_units,evidence) values($1,$2,$3,$4,$5,$6,$7,$8,$9)", app, id, actor.Username, state == "succeeded", in.Known, in.Input, in.Output, in.Cached, in.Evidence)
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
		tag, e := u.Exec(u.ctx, `update attempts a set confirmed_cost=$4 from requests o where a.app=$1 and a.id=$2 and a.n=$3 and o.app=a.app and o.id=a.id and o.state <> 'running'`, app, id, in.Attempt, in.Cost)
		check(e)
		require(tag.RowsAffected() == 1, 409, "attempt_not_terminal")
		u.exec("insert into cost_reconciliations(app,id,n,actor,amount,evidence) values($1,$2,$3,$4,$5,$6)", app, id, in.Attempt, actor.Username, in.Cost, in.Evidence)
		u.adminAudit("cost.reconcile", id)
	})
	c.JSON(200, gin.H{"id": id, "confirmed_cost": in.Cost})
}
