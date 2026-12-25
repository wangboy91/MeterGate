package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func rows(ctx context.Context, q querier, sql string, args ...any) []M {
	r, e := q.Query(ctx, "select row_to_json(t) from ("+sql+") t", args...)
	check(e)
	defer r.Close()
	out := []M{}
	for r.Next() {
		var v M
		check(r.Scan(&v))
		out = append(out, v)
	}
	check(r.Err())
	return out
}

// All quantities in this view are calculated from lots and outstanding
// orders, not by adding ledger events or relying on an expiry worker.
const accountsSQL = `with balances as (
 select app,member,currency,
 coalesce(sum(remaining) filter(where not reversed and (expires_at is null or expires_at>now())),0)::bigint as available,
 coalesce(sum(remaining) filter(where not reversed and expires_at>now() and expires_at<=now()+interval '7 days'),0)::bigint as expiring
 from lots where app=$1%s group by app,member,currency
), spending as (
 select app,member,currency,
 coalesce(sum(budget) filter(where state in ('open','pending') and mode='pre'),0)::bigint frozen,
 coalesce(sum(budget) filter(where state in ('open','pending') and mode='post'),0)::bigint inflight,
 coalesce(sum(credit) filter(where state in ('open','pending')),0)::bigint credit_held,
 coalesce(sum(credit) filter(where state in ('settled','partial')),0)::bigint debt
 from orders where app=$1%s group by app,member,currency
), wallets as (
 select member,currency,credit_limit,coalesce(available,0) as available,coalesce(expiring,0) expiring,
 coalesce(frozen,0) frozen,coalesce(inflight,0) inflight,coalesce(credit_held,0) credit_held,coalesce(debt,0) debt
 from balances full join spending using(app,member,currency) join currencies c on c.app=$1 and c.code=currency
)
 select *,available+frozen+inflight-credit_held-debt as balance,available+greatest(0,credit_limit-credit_held-debt) as capacity from wallets`

func (s *server) read(ctx context.Context, app, scope, action string, q url.Values) any {
	member, currency, search := q.Get("member"), q.Get("currency"), q.Get("q")
	if scope != "admin" && (action == "movements" || action == "accounts" || action == "orders" || action == "lots") {
		id(member)
	}
	offset := 0
	if raw := q.Get("offset"); raw != "" {
		var e error
		offset, e = strconv.Atoi(raw)
		must(e == nil && offset >= 0 && offset <= 1e7, 400, "分页参数错误")
	}
	condition := ` where ($2='' or member=$2) and ($3='' or currency=$3) and ($4='' or member=$4 `
	collection := func(sql string) any {
		return rows(ctx, s.pool, sql+" limit 100 offset $5", app, member, currency, search, offset)
	}
	switch action {
	case "keys":
		must(scope == "admin", 403, "需要管理权限")
		return rows(ctx, s.pool, "select id,name,scope,revoked,created_at from api_keys where app=$1 order by created_at desc", app)
	case "currencies":
		return rows(ctx, s.pool, "select code,name,priority,credit_limit,disabled from currencies where app=$1 order by code", app)
	case "plans":
		return rows(ctx, s.pool, "select distinct on(code) code,name,currency,version,fixed,rates,required,mode,created_at from plans where app=$1 order by code,version desc", app)
	case "quote":
		var version int
		var fixed int64
		var code, mode string
		var rates map[string]int64
		check(s.pool.QueryRow(ctx, "select currency,mode,version,fixed,rates from plans where app=$1 and code=$2 order by version desc limit 1", app, id(q.Get("plan"))).Scan(&code, &mode, &version, &fixed, &rates))
		if fixed == 0 {
			var quantities map[string]int64
			must(json.Unmarshal([]byte(q.Get("quantities")), &quantities) == nil && len(quantities) > 0, 400, "请提供 quantities")
			var milli int64
			for k, n := range quantities {
				rate, ok := rates[k]
				must(ok, 400, "未知计价项目")
				milli += positive(n) * rate
				must(milli <= limit*1000, 400, "金额超限")
			}
			fixed = (milli + 999) / 1000
		}
		return M{"currency": code, "mode": mode, "version": version, "amount": fixed}
	case "accounts":
		// Filter before both aggregates, including with generic prepared plans.
		predicate := ""
		if member != "" {
			predicate = " and member=$2"
		}
		wallets := fmt.Sprintf(accountsSQL, predicate, predicate)
		return collection("select * from (" + wallets + ") w" + condition + ") order by available desc,member,currency")
	case "lots":
		return collection(`select *,expires_at<=now() as expired from lots` + condition + " or id=$4) and app=$1 order by created_at desc,id")
	case "orders":
		return collection("select * from orders" + condition + " or id=$4) and app=$1 order by created_at desc,id")
	case "movements":
		return collection("select * from movements" + condition + " or reference=$4) and app=$1 order by seq desc")
	case "order":
		ref := id(q.Get("id"))
		// The snapshot, items and allocations must come from the same statement.
		data := rows(ctx, s.pool, `select o.*,p.name as plan_name,p.fixed,p.rates,p.required,
    coalesce((select json_agg(i order by i.created_at) from items i where i.app=o.app and i.order_id=o.id),'[]') as items,
    coalesce((select json_agg(json_build_object('lot_id',a.lot_id,'source',l.source,'amount',a.amount,'original',a.original,'expires_at',l.expires_at) order by a.seq)
       from allocations a join lots l on l.app=a.app and l.id=a.lot_id where a.app=o.app and a.order_id=o.id),'[]') as allocations
    from orders o left join plans p on p.app=o.app and p.code=o.plan and p.version=o.version where o.app=$1 and o.id=$2`, app, ref)
		must(len(data) == 1, 404, "订单不存在")
		return data[0]
	case "summary":
		must(scope == "admin", 403, "需要管理权限")
		return rows(ctx, s.pool, `with w as (`+fmt.Sprintf(accountsSQL, "", "")+`)
  select c.code,c.name,count(w.member) members,coalesce(sum(w.available),0) available,
  coalesce(sum(w.frozen),0) frozen,coalesce(sum(w.inflight),0) inflight,
  coalesce(sum(w.expiring),0) expiring,coalesce(sum(w.debt),0) debt,
  (select count(*) from orders o where o.app=c.app and o.currency=c.code and o.state='pending') pending,
  (select coalesce(sum(amount),0) from movements m where m.app=c.app and m.currency=c.code and m.action='grant' and created_at>=date_trunc('day',now(),'UTC')) issued,
  (select coalesce(sum(due-refunded),0) from orders o where o.app=c.app and o.currency=c.code and state in ('settled','partial')) spent
  from currencies c left join w on w.currency=c.code where c.app=$1 group by c.app,c.code order by c.code`, app)
	case "trend":
		must(scope == "admin", 403, "需要管理权限")
		return rows(ctx, s.pool, `with days as (select (now() at time zone 'UTC')::date-i as d from generate_series(0,6) i)
   select to_char(d,'MM/DD') as day,coalesce(sum(amount) filter(where action='grant'),0) as issued,
   coalesce(sum(amount) filter(where action='charge' or action='settle' and state='settled'),0) as spent
   from days left join (select m.created_at,m.action,m.amount,m.state from movements m where m.app=$1 and currency=$2 and m.created_at>=date_trunc('day',now(),'UTC')-interval '6 days') t
   on (t.created_at at time zone 'UTC')::date=d group by d order by d`, app, currency)
	default:
		panic(fault{404, "查询不存在"})
	}
}
