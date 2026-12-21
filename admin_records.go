package main

import (
	"encoding/json"
	"fmt"
	"strconv"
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
	case "logs":
		sql = `select o.id,o.member,o.feature,l.alias,o.modality,o.state,l.mode,l.mode,o.access_key_id,a.supplier,a.model,a.input_units,a.cached_units,a.output_units,o.currency,o.points,
 o.created,l.expires from request_logs l join operations o using(app,id)
 left join lateral(select supplier,model,input_units,cached_units,output_units from attempts where app=o.app and id=o.id order by n desc limit 1) a on true
	 where l.app=$1 and l.expires>now() and ($2='' or o.id=$2 or o.member=$2 or o.feature=$2 or l.alias=$2) order by o.created desc,o.id desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "modality", "state", "mode", "log_mode", "key_id", "supplier", "model", "input", "cached", "output", "currency", "points", "created", "expires"}
	case "attempts":
		sql = `select o.id,o.parent,o.member,o.feature,o.alias,o.state,o.modality,a.n,a.supplier,a.provider,a.model,a.protocol,a.lane,a.status,a.input_units,a.cached_units,a.output_units,a.provider_usage,a.created`
		cols = []string{"id", "parent", "member", "feature", "alias", "state", "modality", "attempt", "supplier", "provider", "model", "protocol", "lane", "status", "input", "cached", "output", "provider_usage", "created"}
		if actor.Role == "platform" {
			sql += ",a.cost,a.confirmed_cost,a.reserved"
			cols = append(cols, "cost", "confirmed_cost", "reserved")
		}
		sql += ` from attempts a join operations o using(app,id) where o.app=$1 and ($2='' or o.id=$2 or o.parent=$2 or o.member=$2 or o.feature=$2 or o.alias=$2) order by a.created desc,o.id desc,a.n desc limit 100`
	case "requests":
		feature, alias := c.Query("feature"), c.Query("alias")
		require(len(feature) <= 128 && len(alias) <= 128, 400, "invalid_search")
		args = append(args, feature, alias)
		sql = `select o.id,o.member,o.feature,o.alias,o.modality,o.state,a.supplier,a.model,a.input_units,a.cached_units,a.output_units,o.currency,o.debit_mode,o.points,o.due,o.parent,o.created
 from operations o left join lateral(select supplier,model,input_units,cached_units,output_units from attempts where app=o.app and id=o.id order by n desc limit 1) a on true
 where o.app=$1 and o.kind='call' and ($2='' or o.id=$2 or o.member=$2 or o.parent=$2 or o.feature=$2 or o.alias=$2)
 and ($3='' or o.feature=$3) and ($4='' or o.alias=$4) order by o.created desc,o.id desc limit 100`
		cols = []string{"id", "member", "feature", "alias", "modality", "state", "supplier", "model", "input", "cached", "output", "currency", "mode", "points", "due", "parent", "created"}
	case "orders", "tasks":
		sql = `select id,parent,member,feature,modality,state,currency,debit_mode,points,due,created from operations where app=$1 and ($2='' or id=$2 or member=$2 or parent=$2 or feature=$2)`
		cols = []string{"id", "parent", "member", "feature", "modality", "state", "currency", "mode", "points", "due", "created"}
		switch c.Param("kind") {
		case "orders":
			sql += " and kind='order'"
		case "tasks":
			sql += " and kind='call' and modality in ('image','video','speech','transcriptions')"
		}
		sql += " order by created desc,id desc limit 100"
	case "members":
		sql = `with wallets as (
 select member,currency from grants where app=$1 and ($2='' or member=$2)
 union select member,currency from operations where app=$1 and ($2='' or member=$2) and (kind='call' or kind='order')
 ), credits as (
 select member,currency,sum(credit)::bigint as used from operations where app=$1 and ($2='' or member=$2) and state in ('held','sent','review','paid') group by member,currency
 ), balances as (
 select g.member,g.currency,count(*)::bigint as lots,coalesce(sum(case when g.reversed or(g.expires is not null and g.expires<=now()) then 0 else g.amount-coalesce(x.spent,0) end),0)::bigint as available
 from grants g left join lateral(select sum(a.qty) spent from allocations a join operations o using(app,id) where a.app=g.app and a.source=g.source and o.state in ('held','sent','review','paid')) x on true
 where g.app=$1 and ($2='' or g.member=$2) group by g.member,g.currency
 ) select w.member,w.currency,coalesce(b.lots,0),coalesce(b.available,0)-coalesce(c.used,0) from wallets w
 left join balances b using(member,currency) left join credits c using(member,currency) order by w.member,w.currency limit 100`
		cols = []string{"member", "currency", "lots", "balance"}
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

// The request remains traceable through immutable accounting and attempt records even after optional logs expire.
func (s *Server) adminRequestDetail(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	ctx := c.Request.Context()
	rows, e := s.pool.Query(ctx, `select id,member,feature,alias,modality,parent,access_key_id,state,currency,debit_mode,points,due,usage_milli,expected_milli,config_revision,billing,created
 from operations where app=$1 and id=$2 and kind='call'`, app, id)
	check(e)
	items := tableRows(rows, []string{"id", "member", "feature", "alias", "modality", "parent", "key_id", "state", "currency", "mode", "points", "due", "usage_milli", "expected_milli", "revision", "pricing", "created"})
	rows.Close()
	require(len(items) == 1, 404, "request_not_found")
	sql := `select n,supplier,provider,model,protocol,lane,status,input_units,cached_units,output_units,provider_usage,created`
	columns := []string{"attempt", "supplier", "provider", "model", "protocol", "lane", "status", "input", "cached", "output", "provider_usage", "created"}
	if actor.Role == "platform" {
		sql += ",cost,confirmed_cost,reserved"
		columns = append(columns, "cost", "confirmed_cost", "reserved")
	}
	rows, e = s.pool.Query(ctx, sql+` from attempts where app=$1 and id=$2 order by n`, app, id)
	check(e)
	attempts := tableRows(rows, columns)
	rows.Close()
	rows, e = s.pool.Query(ctx, `select seq,event,points,currency,created from events where app=$1 and id=$2 order by seq`, app, id)
	check(e)
	events := tableRows(rows, []string{"seq", "event", "points", "currency", "created"})
	rows.Close()
	rows, e = s.pool.Query(ctx, `select mode,request_body,response_body,expires from request_logs where app=$1 and id=$2 and expires>now()`, app, id)
	check(e)
	logs := tableRows(rows, []string{"mode", "request", "response", "expires"})
	rows.Close()
	var savedLog any
	if len(logs) > 0 {
		savedLog = logs[0]
	}
	c.JSON(200, gin.H{"request": items[0], "attempts": attempts, "events": events, "log": savedLog})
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
	require(has([]string{"grants", "reversals", "refunds", "settlements"}, action), 404, "unknown_finance_action")
	rt := s.state.Load()
	_, ok := rt.document.Apps[app]
	require(ok, 404, "unknown_application")
	require(strings.TrimSpace(c.GetHeader("Idempotency-Key")) != "", 400, "id_required")
	id := c.GetHeader("Idempotency-Key")
	validID(id)
	var body map[string]any
	// Keep numeric parsing identical to the finance API.
	var in struct {
		Amount                         int64
		ExpiresAt, Reference, Currency string
	}
	adminBody(c, &in)
	body = map[string]any{}
	if in.Currency != "" {
		body["currency"] = in.Currency
	}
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
	if action == "settlements" {
		c.JSON(200, r.settlements())
		return
	}
	c.JSON(200, r.financeAction(fmt.Sprintf("/v1/%s", action)))
}

func (s *Server) adminTask(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	rows, e := s.pool.Query(c.Request.Context(), `select j.id,j.member,j.feature,j.alias,j.kind,j.provider,j.vendor_id,j.state,o.state,o.currency,o.points,o.due,j.created,j.updated,coalesce(j.result,'{}'::jsonb) from media_jobs j join operations o using(app,id) where j.app=$1 and j.id=$2`, app, id)
	check(e)
	records := tableRows(rows, []string{"id", "member", "feature", "alias", "kind", "provider", "vendor_id", "status", "billing_state", "currency", "points", "due", "created", "updated", "result"})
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

func (s *Server) adminOrderDetail(c *gin.Context) {
	actor := currentAdmin(c)
	app, id := c.Param("app"), c.Param("id")
	actor.access(app)
	var user string
	e := s.pool.QueryRow(c.Request.Context(), "select member from operations where app=$1 and id=$2 and kind='order'", app, id).Scan(&user)
	require(e == nil, 404, "order_not_found")
	r := &request{Server: s, configuration: s.state.Load(), app: app, user: user, c: c}
	c.JSON(200, r.orderDetail())
}
func (s *Server) adminOrderChange(c *gin.Context) {
	actor := currentAdmin(c)
	app, action := c.Param("app"), c.Param("action")
	actor.access(app)
	require(has([]string{"start", "budget", "finish"}, action), 404, "unknown_order_action")
	var in struct {
		Member, Feature, OrderID, ID string
		Amount                       *int64
		Delivered                    bool
	}
	adminBody(c, &in)
	for _, id := range []string{in.Member, in.Feature, in.ID} {
		validID(id)
	}
	if action != "start" {
		validID(in.OrderID)
	}
	b := map[string]any{}
	if action == "start" && in.Amount != nil {
		b["budget"] = json.Number(fmt.Sprint(*in.Amount))
	}
	if action == "budget" {
		require(in.Amount != nil, 400, "invalid_budget")
		b["amount"] = json.Number(fmt.Sprint(*in.Amount))
	}
	if action != "start" {
		b["order_id"] = in.OrderID
	}
	if action == "finish" {
		b["delivered"] = in.Delivered
	}
	r := &request{Server: s, configuration: s.state.Load(), app: app, user: in.Member, id: in.ID, feature: in.Feature, c: c, body: b, adminActor: actor.Username}
	var result any
	switch action {
	case "start":
		result = r.startOrder()
	case "budget":
		result = r.increaseOrder()
	case "finish":
		result = r.finishOrder()
	}
	c.JSON(200, result)
}
