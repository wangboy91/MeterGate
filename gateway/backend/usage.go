package main

import (
	"time"

	"github.com/gin-gonic/gin"
)

// Only the first available price counts. A missing price can still consume
// budget, but is never presented as spend.
const costTotals = `,
 coalesce(sum(a.confirmed_cost),0)::bigint,
 coalesce(sum(a.cost) filter(where a.confirmed_cost is null),0)::bigint,
 coalesce(sum(coalesce(a.confirmed_cost,a.cost)),0)::bigint,
 count(*) filter(where a.confirmed_cost is null and a.cost is null),
 coalesce(sum(a.reserved) filter(where a.confirmed_cost is null and a.cost is null),0)::bigint`

var costColumns = []string{"confirmed_cost", "estimated_cost", "cost", "unknown_cost", "reserved"}

func usageQuery(c *gin.Context, app, filter string, platform bool) (string, []string, []any) {
	// Only SQL expressions from this allowlist can become a grouping key.
	dimension, ok := map[string]string{
		"member": "o.member", "key": "o.access_key_id", "session": "o.session_hash",
		"feature": "o.feature", "alias": "o.alias", "model": "a.model", "modality": "o.modality",
		"request": "o.id", "total": "o.app",
	}[c.DefaultQuery("by", "member")]
	require(ok, 400, "invalid_dimension")
	member, feature, model := c.Query("member"), c.Query("feature"), c.Query("model")
	require(len(member) <= 128 && len(feature) <= 128 && len(model) <= 256, 400, "invalid_search")
	args := []any{app, filter, member, feature, model}
	sql := `select ` + dimension + `,count(distinct o.id),count(*),count(*) filter(where a.status>=400),
 count(distinct o.id) filter(where o.state='failed' or o.state='cancelled'),
 count(distinct o.id) filter(where o.state='review'),
 count(distinct o.id) filter(where o.state='running'),
 count(distinct o.id) filter(where o.affinity_hit),max(a.created),
 count(*) filter(where a.input_units is null and a.status not in (400,401,402,403,429)),
 coalesce(sum(a.input_units) filter(where o.modality='chat'),0)::bigint,
 coalesce(sum(a.cached_units) filter(where o.modality='chat'),0)::bigint,
 coalesce(sum(a.cache_write) filter(where o.modality='chat'),0)::bigint,
 coalesce(sum(a.output_units) filter(where o.modality='chat'),0)::bigint,
 coalesce(sum(a.input_units) filter(where o.modality='image'),0)::bigint,
 coalesce(sum(a.input_units) filter(where o.modality='video'),0)::bigint,
 coalesce(sum(a.input_units) filter(where o.modality='speech'),0)::bigint,
 coalesce(sum(a.input_units) filter(where o.modality='transcriptions'),0)::bigint`
	cols := []string{"dimension", "requests", "attempts", "failures", "failed_requests", "review", "running", "pinned", "last", "unknown", "input", "cached", "written", "output", "images", "video_seconds", "speech_characters", "audio_seconds"}
	if platform {
		sql += costTotals + `,coalesce(sum((a.input_units*a.input_rate+a.output_units*a.output_rate+999)/1000-a.cost) filter(where o.modality='chat'),0)::bigint`
		cols = append(cols, costColumns...)
		cols = append(cols, "savings")
	}
	sql += ` from requests o join attempts a using(app,id)
 where o.app=$1 and ($2='' or o.member=$2 or o.access_key_id=$2 or o.session_hash=$2 or o.feature=$2 or o.alias=$2 or a.model=$2 or o.id=$2)
 and ($3='' or o.member=$3) and ($4='' or o.feature=$4) and ($5='' or a.model=$5)`
	if dimension == "o.session_hash" {
		sql += " and o.session_hash<>''"
	}
	if c.Query("from") != "" || c.Query("to") != "" {
		from, e1 := time.Parse(time.DateOnly, c.Query("from"))
		to, e2 := time.Parse(time.DateOnly, c.Query("to"))
		require(e1 == nil && e2 == nil && !to.Before(from), 400, "invalid_date_range")
		args = append(args, from, to.AddDate(0, 0, 1))
		sql += " and a.created >= $6 and a.created < $7"
	} else {
		switch c.DefaultQuery("period", "month") {
		case "day":
			sql += " and a.created>=date_trunc('day',now(),'UTC')"
		case "month":
			sql += " and a.created>=date_trunc('month',now(),'UTC')"
		case "all":
		default:
			panic(problem{400, "invalid_period"})
		}
	}
	sql += " group by 1 order by max(a.created) desc,1 limit 100"
	return sql, cols, args
}

func (s *Server) overview(c *gin.Context) {
	currentAdmin(c).platform()
	rows, err := s.pool.Query(c.Request.Context(), `select o.app,count(distinct o.member),count(distinct o.id),
 count(distinct o.id) filter(where o.state='review')`+costTotals+`
 from requests o join attempts a using(app,id)
 where a.created>=date_trunc('day',now(),'UTC') group by o.app order by o.app`)
	check(err)
	defer rows.Close()
	c.JSON(200, tableRows(rows, append([]string{"app", "members", "requests", "review"}, costColumns...)))
}
