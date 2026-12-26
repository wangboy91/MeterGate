package main

import (
	"time"
)

const limit int64 = 1_000_000_000

type usageItem struct {
	ID       string `json:"id"`
	Metric   string `json:"metric"`
	Quantity int64  `json:"quantity"`
}
type command struct {
	Required []string         `json:"required"`
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Member   string           `json:"member"`
	Currency string           `json:"currency"`
	Amount   int64            `json:"amount"`
	Note     string           `json:"note"`
	Source   string           `json:"source"`
	Expires  *time.Time       `json:"expires_at"`
	Order    string           `json:"order_id"`
	Mode     string           `json:"mode"`
	Plan     string           `json:"plan"`
	Version  int              `json:"version"`
	Fixed    int64            `json:"fixed"`
	Rates    map[string]int64 `json:"rates"`
	Metric   string           `json:"metric"`
	Quantity int64            `json:"quantity"`
	Priority string           `json:"priority"`
	Credit   int64            `json:"credit_limit"`
	Disabled bool             `json:"disabled"`
	Scope    string           `json:"scope"`
	Items    []usageItem      `json:"items,omitempty"`
}

func positive(n int64) int64 {
	must(n > 0 && n <= limit, 400, "数量须为 1 至 10 亿的整数")
	return n
}
func validMode(mode string) {
	must(mode == "pre" || mode == "post", 400, "扣减方式须为 pre 或 post")
}

type account struct {
	Available   int64 `json:"available"`
	Frozen      int64 `json:"frozen"`
	Inflight    int64 `json:"inflight"`
	Debt        int64 `json:"debt"`
	CreditHeld  int64 `json:"credit_held"`
	CreditLimit int64 `json:"credit_limit"`
	Capacity    int64 `json:"capacity"`
	Balance     int64 `json:"balance"`
}

func (u *unit) balance(member, currency string) account {
	var a account
	check(u.row(`select credit_limit,
 (select coalesce(sum(remaining),0) from lots where app=$1 and member=$2 and currency=$3 and remaining>0 and not reversed and (expires_at is null or expires_at>now())),
 coalesce(sum(budget) filter(where state in ('open','pending') and mode='pre'),0),
 coalesce(sum(budget) filter(where state in ('open','pending') and mode='post'),0),
 coalesce(sum(credit) filter(where state in ('open','pending')),0),
 coalesce(sum(credit) filter(where state in ('settled','partial')),0)
 from currencies c left join orders o on o.app=c.app and o.currency=c.code and o.member=$2 and (o.state in ('open','pending') or o.credit>0)
 where c.app=$1 and c.code=$3 group by c.app,c.code`, u.app, member, currency).Scan(&a.CreditLimit, &a.Available, &a.Frozen, &a.Inflight, &a.CreditHeld, &a.Debt))
	a.Capacity = a.Available + max(0, a.CreditLimit-a.CreditHeld-a.Debt)
	a.Balance = a.Available + a.Frozen + a.Inflight - a.CreditHeld - a.Debt
	return a
}

type order struct {
	ID, Member, Currency, State, Mode, Plan, Priority string
	Version                                           int
	Budget, Credit, Due, Refunded                     int64
}

func (u *unit) getOrder(ref string) order {
	o := order{ID: id(ref)}
	check(u.row("select member,currency,state,mode,plan,version,priority,budget,credit,due,refunded from orders where app=$1 and id=$2", u.app, ref).Scan(&o.Member, &o.Currency, &o.State, &o.Mode, &o.Plan, &o.Version, &o.Priority, &o.Budget, &o.Credit, &o.Due, &o.Refunded))
	return o
}
func (u *unit) save(o order) {
	u.exec("update orders set state=$3,budget=$4,credit=$5,due=$6,refunded=$7,updated_at=now() where app=$1 and id=$2", u.app, o.ID, o.State, o.Budget, o.Credit, o.Due, o.Refunded)
}

type slice struct {
	ref    string
	seq, n int64
}

func (u *unit) slices(sql string, args ...any) []slice {
	r, e := u.tx.Query(u.ctx, sql, args...)
	check(e)
	defer r.Close()
	var out []slice
	for r.Next() {
		var s slice
		check(r.Scan(&s.ref, &s.seq, &s.n))
		out = append(out, s)
	}
	check(r.Err())
	return out
}
func (u *unit) take(ref, lot string, n int64) {
	u.exec("update lots set remaining=remaining-$3 where app=$1 and id=$2", u.app, lot, n)
	u.exec("insert into allocations(app,order_id,lot_id,original,amount) values($1,$2,$3,$4,$4)", u.app, ref, lot, n)
}

// Reservations consume real lots first, then the allowed postpay credit.
// A failed reservation leaves both the lots and credit untouched.
func (u *unit) reserve(o *order, n int64) bool {
	if n == 0 {
		return true
	}
	a := u.balance(o.Member, o.Currency)
	if n > a.Available && (o.Mode != "post" || n > a.Capacity) {
		return false
	}
	parts := u.slices(`select id,0,remaining from lots where app=$1 and member=$2 and currency=$3 and remaining>0
  and not reversed and (expires_at is null or expires_at>now())
  order by array_position(string_to_array($4,','),source),expires_at nulls last,created_at,id`, u.app, o.Member, o.Currency, o.Priority)
	for _, p := range parts {
		qty := min(p.n, n)
		u.take(o.ID, p.ref, qty)
		n -= qty
		if n == 0 {
			break
		}
	}
	o.Credit += n
	return true
}

// Unwind the last consumed units first. The original lot retains its
// expiration, including when it has expired during the lifetime of the order.
func (u *unit) restore(o *order, n int64) {
	c := min(o.Credit, n)
	o.Credit -= c
	n -= c
	if n == 0 {
		return
	}
	for _, p := range u.slices("select lot_id,seq,amount from allocations where app=$1 and order_id=$2 and amount>0 order by seq desc", u.app, o.ID) {
		qty := min(p.n, n)
		u.exec("update allocations set amount=amount-$2 where seq=$1", p.seq, qty)
		u.exec("update lots set remaining=remaining+$3 where app=$1 and id=$2", u.app, p.ref, qty)
		n -= qty
		if n == 0 {
			return
		}
	}
	panic("allocation imbalance")
}

// Allocate free units to the oldest outstanding debts. This also handles a
// postpay reservation that was funded while the order was still open.
func (u *unit) repay(member, currency string) {
	debts := u.slices("select id,0,credit from orders where app=$1 and member=$2 and currency=$3 and state in ('settled','partial') and credit>0 order by updated_at,id", u.app, member, currency)
	if len(debts) == 0 {
		return
	}
	lots := u.slices(`select l.id,0,l.remaining from lots l join currencies c on c.app=l.app and c.code=l.currency
  where l.app=$1 and member=$2 and currency=$3 and remaining>0 and not reversed and (expires_at is null or expires_at>now())
  order by array_position(string_to_array(c.priority,','),source),expires_at nulls last,created_at,l.id`, u.app, member, currency)
	for _, p := range debts {
		left := p.n
		for len(lots) > 0 && left > 0 {
			qty := min(lots[0].n, left)
			u.take(p.ref, lots[0].ref, qty)
			left -= qty
			lots[0].n -= qty
			if lots[0].n == 0 {
				lots = lots[1:]
			}
		}
		if left < p.n {
			u.exec("update orders set credit=$3 where app=$1 and id=$2", u.app, p.ref, left)
		}
		if len(lots) == 0 {
			break
		}
	}
}

func (u *unit) price(o order) (int64, map[string]int64) {
	var fixed int64
	var rates map[string]int64
	if o.Plan != "" {
		check(u.row("select fixed,rates from plans where app=$1 and code=$2 and version=$3", u.app, o.Plan, o.Version).Scan(&fixed, &rates))
	}
	return fixed, rates
}
func (u *unit) itemTotal(orderID string) int64 {
	return u.number("select ceil(coalesce(sum(quantity*rate),0)/1000)::bigint from items where app=$1 and order_id=$2", u.app, orderID)
}
func (u *unit) apply(action string, v command) M {
	o := order{Member: v.Member, Currency: v.Currency, Mode: v.Mode, ID: v.ID, Plan: v.Plan}
	amount := v.Amount
	must(v.Items == nil || (action == "settle" && len(v.Items) > 0 && len(v.Items) <= 60), 400, "仅结算可附带 1 至 60 条用量")
	switch action {
	case "grant", "open", "charge":
		id(o.ID)
		id(o.Member)
		if action != "grant" && o.Plan != "" {
			var currency, mode string
			var fixed int64
			check(u.row("select currency,mode,version,fixed from plans where app=$1 and code=$2 order by version desc limit 1", u.app, id(o.Plan)).Scan(&currency, &mode, &o.Version, &fixed))
			must((o.Currency == "" || o.Currency == currency) && (o.Mode == "" || o.Mode == mode), 409, "方案与账户或扣减方式不符")
			must(v.Version == 0 || v.Version == o.Version, 409, "方案已更新，请重新试算")
			o.Currency = currency
			o.Mode = mode
			if fixed > 0 {
				if amount == 0 {
					amount = fixed
				}
				must(amount >= fixed && (action != "charge" || amount == fixed), 400, "预算或扣减金额与固定价不符")
			} else {
				must(action == "open", 400, "按量计价请先建单")
			}
		}
		if o.Mode == "" {
			o.Mode = "pre"
		}
		validMode(o.Mode)
		positive(amount)
	case "reverse":
		check(u.row("select member,currency,amount from lots where app=$1 and id=$2 and remaining=amount and not reversed", u.app, id(v.ID)).Scan(&o.Member, &o.Currency, &amount))
		must((v.Member == "" || v.Member == o.Member) && (v.Currency == "" || v.Currency == o.Currency), 409, "批次归属不符")
	case "increase", "item", "settle", "cancel", "refund":
		o = u.getOrder(v.Order)
		must((v.Member == "" || v.Member == o.Member) && (v.Currency == "" || v.Currency == o.Currency), 409, "订单归属不符")
	default:
		panic(fault{404, "操作不存在"})
	}
	var priority string
	var disabled bool
	check(u.row("select priority,disabled from currencies where app=$1 and code=$2", u.app, id(o.Currency)).Scan(&priority, &disabled))
	must(!disabled || action == "reverse" || action == "cancel" || action == "refund" || action == "settle", 409, "该积分已停用")
	before := u.balance(o.Member, o.Currency)
	switch action {
	case "grant":
		must(v.Source == "purchase" || v.Source == "gift" || v.Source == "membership", 400, "请选择积分来源")
		if v.Expires != nil {
			must(v.Expires.After(time.Now()), 400, "有效期必须在未来")
		}
		u.exec("insert into lots(app,id,member,currency,source,amount,remaining,expires_at) values($1,$2,$3,$4,$5,$6,$6,$7)", u.app, o.ID, o.Member, o.Currency, v.Source, amount, v.Expires)
	case "reverse":
		u.exec("update lots set reversed=true,remaining=0 where app=$1 and id=$2", u.app, o.ID)
	case "open", "charge":
		o.Priority = priority
		o.State = "open"
		o.Budget = amount
		u.exec(`insert into orders(app,id,member,currency,plan,version,priority,mode,budget,state)
    values($1,$2,$3,$4,$5,$6,$7,$8,$9,'open')`, u.app, o.ID, o.Member, o.Currency, o.Plan, o.Version, o.Priority, o.Mode, o.Budget)
		must(u.reserve(&o, amount), 409, "可用额度不足")
		if action == "charge" {
			o.State = "settled"
			o.Due = amount
		}
	case "increase":
		must(o.State == "open" && o.Budget+positive(amount) <= limit, 409, "订单不可追加")
		must(u.reserve(&o, amount), 409, "可用额度不足")
		o.Budget += amount
	case "item":
		must(o.State == "open", 409, "订单已封单")
		_, rates := u.price(o)
		rate, ok := rates[id(v.Metric)]
		must(ok, 400, "方案未配置此项目")
		u.exec("insert into items(app,order_id,id,metric,quantity,rate) values($1,$2,$3,$4,$5,$6)", u.app, o.ID, id(v.ID), v.Metric, positive(v.Quantity), rate)
		amount = u.itemTotal(o.ID)
		must(amount <= o.Budget, 409, "超出预算，请先追加")
	case "settle":
		must(o.State == "open" || o.State == "pending", 409, "订单已完成或已取消")
		if len(v.Items) > 0 {
			must(o.State == "open" && o.Plan != "" && !disabled, 409, "仅有效的按量预留单可以登记用量")
			_, rates := u.price(o)
			ids, metrics := []string{}, []string{}
			quantities, prices := []int64{}, []int64{}
			for _, it := range v.Items {
				rate, ok := rates[id(it.Metric)]
				must(ok, 400, "方案未配置此项目")
				ids = append(ids, id(it.ID))
				metrics = append(metrics, it.Metric)
				quantities = append(quantities, positive(it.Quantity))
				prices = append(prices, rate)
			}
			u.exec(`insert into items(app,order_id,id,metric,quantity,rate)
                select $1,$2,i,m,q,p from unnest($3::text[],$4::text[],$5::bigint[],$6::bigint[]) t(i,m,q,p) order by i`, u.app, o.ID, ids, metrics, quantities, prices)
		}
		if o.State == "pending" {
			must(amount == 0 || amount == o.Due, 409, "已确认的应扣金额不可更改")
			amount = o.Due
		} else if o.Plan != "" {
			fixed, _ := u.price(o)
			if fixed == 0 {
				missing := u.number(`select count(*) from plans p cross join lateral unnest(p.required) r(metric)
                    where p.app=$1 and p.code=$2 and p.version=$3 and not exists
                    (select 1 from items i where i.app=p.app and i.order_id=$4 and i.metric=r.metric)`, u.app, o.Plan, o.Version, o.ID)
				must(missing == 0, 409, "订单尚有必填的计价项目未登记")
				fixed = u.itemTotal(o.ID)
				must(fixed <= o.Budget, 409, "超出预算，请先追加")
			}
			must(amount == 0 || amount == fixed, 409, "应扣金额与原方案不符")
			amount = fixed
		}
		positive(amount)
		o.Due = amount
		if amount > o.Budget && !u.reserve(&o, amount-o.Budget) {
			o.State = "pending"
		} else {
			if o.Budget > amount {
				u.restore(&o, o.Budget-amount)
			}
			o.State = "settled"
		}
	case "cancel":
		must(o.State == "open" || o.State == "pending", 409, "仅未完成订单可取消")
		amount = o.Budget
		u.restore(&o, amount)
		o.State = "cancelled"
	case "refund":
		must(o.State == "settled" || o.State == "partial", 409, "该订单不可退款")
		if amount == 0 {
			amount = o.Due - o.Refunded
		}
		must(positive(amount) <= o.Due-o.Refunded, 409, "退款超出原扣减额")
		u.restore(&o, amount)
		o.Refunded += amount
		o.State = "partial"
		if o.Refunded == o.Due {
			o.State = "refunded"
		}
	}
	if o.State != "" {
		u.save(o)
	}
	u.repay(o.Member, o.Currency)
	after := u.balance(o.Member, o.Currency)
	delta := after.Available - before.Available
	seq := u.number(`insert into movements(app,member,currency,action,reference,amount,delta,available,actor,note,state)
 values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) returning seq`, u.app, o.Member, o.Currency, action, o.ID, amount, delta, after.Available, u.actor, v.Note, o.State)
	return M{"seq": seq, "reference": o.ID, "action": action, "member": o.Member, "currency": o.Currency, "amount": amount, "state": o.State, "due": o.Due, "refunded": o.Refunded, "version": o.Version, "delta": delta, "account": after}
}
