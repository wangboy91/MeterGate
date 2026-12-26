package main

import (
	"context"
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// A plain 404 is not proof that an earlier POST is no longer in flight.
// Closing an absent ID races that POST on the same unique index. The
// tombstone has no attempt or cost and cannot match a generation digest.
func (r *request) status() any {
	ref := r.c.Param("id")
	require(valid.MatchString(ref), 400, "invalid_id")
	require(r.caller.Mode == "" && r.caller.boundUser == "", 403, "application_key_required")
	f := r.plan()
	closing := r.c.Request.Method == "POST"
	alias := str(r.body["model"])
	if closing {
		require(r.id == ref && len(r.body) == 1 && valid.MatchString(alias), 400, "invalid_close")
		require((len(r.caller.aliases) == 0 || has(r.caller.aliases, alias)) && len(r.caller.allowedRoutes(f, alias, r.configuration)) > 0 && r.configuration.document.Aliases[alias].Kind == "chat", 403, "alias_denied")
	}
	out := gin.H{"id": ref}
	r.transaction(func(u *unit) {
		if closing {
			u.exec(`insert into requests(app,id,member,feature,alias,modality,digest,state,access_key_id,config_revision,access_mode,execution_node)
                values($1,$2,$3,$4,$5,'chat','closed','cancelled',$6,$7,$8,$9) on conflict(app,id) do nothing`, r.app, ref, r.user, r.feature, alias, r.caller.keyID, r.configuration.revision, r.caller.accessMode(), r.textNode)
		}
		var state, model string
		var in, outTokens *int64
		err := u.row(`select r.state,r.alias,a.input_units,a.output_units from requests r
            left join lateral(select input_units,output_units from attempts where app=r.app and id=r.id order by n desc limit 1) a on true
            where r.app=$1 and r.id=$2 and r.member=$3 and r.feature=$4 and r.access_key_id=$5 and r.modality='chat'`, r.app, ref, r.user, r.feature, r.caller.keyID).Scan(&state, &model, &in, &outTokens)
		require(err != pgx.ErrNoRows, 404, "missing_request")
		check(err)
		require(len(r.caller.aliases) == 0 || has(r.caller.aliases, model), 403, "alias_denied")
		require(!closing || model == alias, 409, "id_conflict")
		out["state"], out["model"] = state, model
		if state == "succeeded" && in != nil && outTokens != nil {
			out["usage"] = gin.H{"prompt_tokens": *in, "completion_tokens": *outTokens}
		}
	})
	return out
}

// A crash during final accounting can strand a reservation even if the
// process survives. Never auto-resubmit or release unknown upstream costs.
func (s *Server) reviewStale(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `with stale as (
        select app,id from requests where execution_node=$1 and modality='chat' and state='running'
        and created<now()-interval '10 minutes' limit 200 for update skip locked)
        update requests r set state='review' from stale where r.app=stale.app and r.id=stale.id`, s.textNode)
	return err
}
func (s *Server) monitorText() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.reviewStale(ctx)
		cancel()
		if err != nil {
			log.Print("stale request check failed")
		}
	}
}
