package main

import (
	"encoding/json"
	"fmt"
	"strings"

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
	var sql string
	var cols []string
	switch c.Param("kind") {
	case "logs":
		sql = `select o.id,o.member,o.feature,l.alias,o.state,l.mode,
 (select sum(input_units)::bigint from attempts a where a.app=o.app and a.id=o.id),
 (select sum(output_units)::bigint from attempts a where a.app=o.app and a.id=o.id),
 o.created,l.expires from request_logs l join operations o using(app,id)
 where l.app=$1 and l.expires>now() and ($2='' or o.id=$2 or o.member=$2 or o.feature=$2 or l.alias=$2) order by o.created desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "state", "mode", "input", "output", "created", "expires"}
	case "attempts":
		sql = `select o.id,o.parent,o.member,o.feature,o.state,a.provider,a.model,a.lane,a.status,a.input_units,a.output_units,a.created`
		cols = []string{"id", "parent", "member", "feature", "state", "provider", "model", "lane", "status", "input", "output", "created"}
		if actor.Role == "platform" {
			sql += ",a.cost,a.reserved"
			cols = append(cols, "cost", "reserved")
		}
		sql += ` from attempts a join operations o using(app,id) where o.app=$1 and ($2='' or o.id=$2 or o.parent=$2 or o.member=$2 or o.feature=$2) order by a.created desc,a.n desc limit 100`
	case "requests", "orders", "tasks":
		sql = `select id,parent,member,feature,modality,state,points,created from operations where app=$1 and ($2='' or id=$2 or member=$2 or parent=$2 or feature=$2)`
		cols = []string{"id", "parent", "member", "feature", "modality", "state", "points", "created"}
		switch c.Param("kind") {
		case "orders":
			sql += " and kind='order'"
		case "tasks":
			sql += " and kind='call' and modality in ('speech','transcriptions')"
		default:
			sql += " and kind='call'"
		}
		sql += " order by created desc limit 100"
	case "members":
		sql = `select member,count(*)::bigint,coalesce(sum(available),0)::bigint from
  (select g.member,g.source,case when g.reversed or(g.expires is not null and g.expires<=now()) then 0 else g.amount-coalesce(sum(a.qty) filter(where o.state in ('held','sent','review','paid')),0) end as available
   from grants g left join allocations a using(app,source) left join operations o on a.app=o.app and a.id=o.id
   where g.app=$1 and ($2='' or g.member=$2)
   group by g.app,g.source) x group by member order by member limit 100`
		cols = []string{"member", "lots", "balance"}
	default:
		panic(problem{404, "unknown_records"})
	}
	rows, e := s.pool.Query(c.Request.Context(), sql, app, filter)
	check(e)
	defer rows.Close()
	c.JSON(200, tableRows(rows, cols))
}
func (s *Server) adminWallet(c *gin.Context) {
	a := currentAdmin(c)
	app, member := c.Param("app"), c.Param("member")
	a.access(app)
	validID(member)
	rt := s.state.Load()
	_, ok := rt.document.Apps[app]
	require(ok, 404, "unknown_application")
	r := &request{Server: s, configuration: rt, c: c, app: app, user: member}
	c.JSON(200, r.balance())
}
func (s *Server) adminWalletChange(c *gin.Context) {
	a := currentAdmin(c)
	app, member := c.Param("app"), c.Param("member")
	a.access(app)
	validID(member)
	action := c.Param("action")
	require(has([]string{"grants", "reversals", "refunds"}, action), 404, "unknown_finance_action")
	rt := s.state.Load()
	_, ok := rt.document.Apps[app]
	require(ok, 404, "unknown_application")
	require(strings.TrimSpace(c.GetHeader("Idempotency-Key")) != "", 400, "id_required")
	id := c.GetHeader("Idempotency-Key")
	validID(id)
	var body map[string]any
	// Keep numeric parsing identical to the finance API.
	var in struct {
		Amount               int64
		ExpiresAt, Reference string
	}
	adminBody(c, &in)
	body = map[string]any{}
	if action == "grants" {
		body["amount"] = json.Number(fmt.Sprint(in.Amount))
		if in.ExpiresAt != "" {
			body["expires_at"] = in.ExpiresAt
		}
	} else {
		body["reference"] = in.Reference
		validID(in.Reference)
	}
	r := &request{Server: s, configuration: rt, c: c, app: app, user: member, id: id, body: body, adminActor: a.Username}
	c.JSON(200, r.financeAction(fmt.Sprintf("/v1/%s", action)))
}
