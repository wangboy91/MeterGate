package main

import (
	"fmt"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

func tableRows(rows pgx.Rows, columns []string) []gin.H {
	out := []gin.H{}
	for rows.Next() {
		v, e := rows.Values()
		check(e)
		row := gin.H{}
		for i, key := range columns {
			row[key] = v[i]
		}
		out = append(out, row)
	}
	check(rows.Err())
	return out
}
func (s *Server) records(c *gin.Context) {
	actor := currentAdmin(c)
	app := c.Param("app")
	actor.access(app)
	_, exists := s.state.Load().document.Apps[app]
	require(exists, 404, "unknown_application")
	filter := c.Query("q")
	require(len(filter) <= 128, 400, "invalid_search")
	offset := 0
	if raw := c.Query("offset"); raw != "" {
		var err error
		offset, err = strconv.Atoi(raw)
		require(err == nil && offset >= 0 && offset <= 1000000, 400, "invalid_offset")
	}
	var sql string
	var cols []string
	args := []any{app, filter}
	switch c.Param("kind") {
	case "usage":
		sql, cols, args = usageQuery(c, app, filter, actor.Role == "platform")
	case "logs":
		sql = `select o.id,o.member,o.feature,l.alias,o.modality,o.state,l.mode,o.access_key_id,a.supplier,a.model,a.input_units,a.cached_units,a.output_units,
 o.created,l.expires,o.session_hash,o.affinity_hit,o.first_ms,o.access_mode from request_logs l join requests o using(app,id)
 left join lateral(select supplier,model,input_units,cached_units,output_units from attempts where app=o.app and id=o.id order by n desc limit 1) a on true
	 where l.app=$1 and l.expires>now() and ($2='' or o.id=$2 or o.member=$2 or o.feature=$2 or l.alias=$2 or o.session_hash=$2 or o.access_key_id=$2) order by o.created desc,o.id desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "modality", "state", "log_mode", "key_id", "supplier", "model", "input", "cached", "output", "created", "expires", "session", "affinity", "first_ms", "access_mode"}
	case "attempts":
		sql = `select o.id,o.member,o.feature,o.alias,o.state,o.modality,a.n,a.supplier,a.provider,a.model,a.protocol,a.lane,a.status,a.input_units,a.cached_units,a.output_units,a.provider_usage,a.created`
		cols = []string{"id", "member", "feature", "alias", "state", "modality", "attempt", "supplier", "provider", "model", "protocol", "lane", "status", "input", "cached", "output", "provider_usage", "created"}
		if actor.Role == "platform" {
			sql += ",a.cost,a.confirmed_cost,a.reserved"
			cols = append(cols, "cost", "confirmed_cost", "reserved")
		}
		sql += ` from attempts a join requests o using(app,id) where o.app=$1 and ($2='' or o.id=$2 or o.member=$2 or o.feature=$2 or o.alias=$2 or o.session_hash=$2 or o.access_key_id=$2) order by a.created desc,o.id desc,a.n desc limit 100`
	case "requests":
		feature, alias := c.Query("feature"), c.Query("alias")
		require(len(feature) <= 128 && len(alias) <= 128, 400, "invalid_search")
		args = append(args, feature, alias)
		sql = `select o.id,o.member,o.feature,o.alias,o.modality,o.state,a.supplier,a.model,a.input_units,a.cached_units,a.output_units,o.created,o.access_key_id,o.session_hash,o.affinity_hit,o.first_ms,o.access_mode
 from requests o left join lateral(select supplier,model,input_units,cached_units,output_units from attempts where app=o.app and id=o.id order by n desc limit 1) a on true
 where o.app=$1 and ($2='' or o.id=$2 or o.member=$2 or o.feature=$2 or o.alias=$2 or o.session_hash=$2 or o.access_key_id=$2)
 and ($3='' or o.feature=$3) and ($4='' or o.alias=$4) order by o.created desc,o.id desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "modality", "state", "supplier", "model", "input", "cached", "output", "created", "key_id", "session", "affinity", "first_ms", "access_mode"}
	case "tasks":
		sql = `select id,member,feature,alias,kind,state,created,updated from media_jobs where app=$1 and ($2='' or id=$2 or member=$2 or feature=$2) order by created desc,id desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "modality", "state", "created", "updated"}
	default:
		panic(problem{404, "unknown_records"})
	}
	args = append(args, offset)
	sql += fmt.Sprintf(" offset $%d", len(args))
	rows, e := s.pool.Query(c.Request.Context(), sql, args...)
	check(e)
	defer rows.Close()
	c.JSON(200, tableRows(rows, cols))
}

// The request remains traceable through request and attempt records even after optional logs expire.
func (s *Server) adminRequestDetail(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	ctx := c.Request.Context()
	rows, e := s.pool.Query(ctx, `select id,member,feature,alias,modality,access_key_id,state,config_revision,created,session_hash,affinity_hit,first_ms,access_mode
 from requests where app=$1 and id=$2`, app, id)
	check(e)
	items := tableRows(rows, []string{"id", "member", "feature", "alias", "modality", "key_id", "state", "revision", "created", "session", "affinity", "first_ms", "access_mode"})
	rows.Close()
	require(len(items) == 1, 404, "request_not_found")
	sql := `select n,supplier,provider,model,protocol,lane,status,input_units,cached_units,output_units,provider_usage,created,cache_write`
	columns := []string{"attempt", "supplier", "provider", "model", "protocol", "lane", "status", "input", "cached", "output", "provider_usage", "created", "written"}
	if actor.Role == "platform" {
		sql += ",cost,confirmed_cost,reserved,cost_unit,input_rate,output_rate,cache_read_rate,cache_write_rate"
		columns = append(columns, "cost", "confirmed_cost", "reserved", "cost_unit", "input_rate", "output_rate", "cache_read_rate", "cache_write_rate")
	}
	rows, e = s.pool.Query(ctx, sql+` from attempts where app=$1 and id=$2 order by n`, app, id)
	check(e)
	attempts := tableRows(rows, columns)
	rows.Close()
	rows, e = s.pool.Query(ctx, `select mode,request_body,response_body,expires from request_logs where app=$1 and id=$2 and expires>now()`, app, id)
	check(e)
	logs := tableRows(rows, []string{"mode", "request", "response", "expires"})
	rows.Close()
	var savedLog any
	if len(logs) > 0 {
		savedLog = logs[0]
	}
	c.JSON(200, gin.H{"request": items[0], "attempts": attempts, "log": savedLog})
}
func (s *Server) adminTask(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	rows, e := s.pool.Query(c.Request.Context(), `select j.id,j.member,j.feature,j.alias,j.kind,j.provider,j.vendor_id,j.state,o.state,j.created,j.updated,coalesce(j.result,'{}'::jsonb) from media_jobs j join requests o using(app,id) where j.app=$1 and j.id=$2`, app, id)
	check(e)
	records := tableRows(rows, []string{"id", "member", "feature", "alias", "kind", "provider", "vendor_id", "status", "state", "created", "updated", "result"})
	rows.Close()
	require(len(records) == 1, 404, "missing_task")
	c.JSON(200, records[0])
}
func (s *Server) adminTaskCancel(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	var member string
	e := s.pool.QueryRow(c.Request.Context(), "select member from media_jobs where app=$1 and id=$2", app, id).Scan(&member)
	require(e == nil, 404, "missing_task")
	r := &request{Server: s, configuration: s.state.Load(), app: app, user: member, c: c, adminActor: actor.Username}
	c.JSON(200, r.cancelMedia())
}
