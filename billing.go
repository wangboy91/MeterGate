package main

import (
	"encoding/json"
	"github.com/gin-gonic/gin"
	"metergate/db"
	"strconv"
	"strings"
)

type PointType struct {
	Name        string
	CreditLimit int64
	Disabled    bool
}
type Rate struct {
	Metric, Spec string
	Milli        int64
}
type billing struct {
	Currency, Mode string
	Price, PerK    int64
	Rates          []Rate
	Order          bool
	Required       []string
}

const defaultCurrency = "general"

func normalizeFeature(f Feature) Feature {
	if f.Currency == "" {
		f.Currency = defaultCurrency
	}
	if f.DebitMode == "" {
		f.DebitMode = "pre"
	}
	return f
}
func pointTypes(a App) map[string]PointType {
	if a.PointTypes != nil {
		if _, ok := a.PointTypes[defaultCurrency]; ok {
			return a.PointTypes
		}
	}
	out := map[string]PointType{defaultCurrency: {Name: "通用积分"}}
	for k, v := range a.PointTypes {
		out[k] = v
	}
	return out
}
func validateBilling(f Feature, a App) {
	_, ok := pointTypes(a)[f.Currency]
	require(ok && has([]string{"pre", "post", "meter"}, f.DebitMode), 400, "invalid_billing")
	require(f.DebitMode != "meter" || !f.Order, 400, "meter_order_unsupported")
	require(len(f.Rates) <= 100, 400, "too_many_rates")
	seen := map[[2]string]bool{}
	for _, rate := range f.Rates {
		key := [2]string{rate.Metric, rate.Spec}
		require(has([]string{"input_token", "cached_token", "output_token", "image", "video_second", "speech_character", "audio_second", "call", "business_event"}, rate.Metric) && len(rate.Spec) <= 40 && (rate.Metric != "business_event" || valid.MatchString(rate.Spec)) && rate.Milli >= 0 && rate.Milli <= 100000000 && !seen[key], 400, "invalid_rate")
		seen[key] = true
	}
}
func billFor(f Feature) billing {
	f = normalizeFeature(f)
	return billing{f.Currency, f.DebitMode, f.Price, f.PerK, f.Rates, f.Order, f.Required}
}
func decodeBilling(raw []byte, legacy int64) billing {
	var b billing
	check(json.Unmarshal(raw, &b))
	if b.Mode == "" {
		b = billing{Currency: defaultCurrency, Mode: "pre", Price: legacy}
	}
	return b
}
func (b billing) variable() bool { return b.PerK > 0 || len(b.Rates) > 0 }
func (b billing) metricRate(metric, spec string) (int64, bool) {
	var fallback int64
	var found bool
	for _, rate := range b.Rates {
		if rate.Metric != metric {
			continue
		}
		if rate.Spec == spec && spec != "" {
			return rate.Milli, true
		}
		if rate.Spec == "" {
			fallback = rate.Milli
			found = true
		}
	}
	return fallback, found
}
func metrics(kind string, res result) map[string]int64 {
	switch kind {
	case "chat":
		return map[string]int64{"input_token": max(0, res.input-res.cached), "cached_token": res.cached, "output_token": res.output}
	case "image":
		return map[string]int64{"image": res.input}
	case "video":
		return map[string]int64{"video_second": res.input}
	case "speech":
		return map[string]int64{"speech_character": res.input}
	case "transcriptions":
		return map[string]int64{"audio_second": res.input}
	}
	return nil
}
func (b billing) amount(kind, spec string, res result) (int64, bool) {
	if b.Mode == "meter" {
		return 0, true
	}
	if !b.variable() {
		if b.Order {
			return 0, true
		}
		return b.Price * 1000, true
	}
	if !res.known {
		return 0, false
	}
	if len(b.Rates) == 0 {
		return (res.input + res.output) * b.PerK, true
	}
	if kind == "image" && len(res.imageCounts) > 0 {
		var total int64
		for size, count := range res.imageCounts {
			rate, ok := b.metricRate("image", size)
			if !ok {
				if _, call := b.metricRate("call", spec); !call {
					return 0, false
				}
			}
			total += count * rate
		}
		if rate, ok := b.metricRate("call", spec); ok {
			total += rate
		}
		return total, total >= 0 && total <= 1e12
	}
	var total int64
	var matched bool
	for metric, qty := range metrics(kind, res) {
		rate, ok := b.metricRate(metric, spec)
		if !ok && metric == "cached_token" {
			rate, ok = b.metricRate("input_token", spec)
		}
		if ok {
			total += qty * rate
			matched = true
		}
	}
	if rate, ok := b.metricRate("call", spec); ok {
		total += rate
		matched = true
	}
	return total, matched && total >= 0 && total <= 1e12
}
func (b billing) validateSpec(kind, spec string) {
	if len(b.Rates) == 0 {
		return
	}
	_, call := b.metricRate("call", spec)
	if kind == "chat" {
		_, in := b.metricRate("input_token", spec)
		_, out := b.metricRate("output_token", spec)
		require(call || in && out, 400, "missing_rate")
	} else {
		for metric := range metrics(kind, result{}) {
			_, ok := b.metricRate(metric, spec)
			require(ok || call, 400, "missing_rate")
		}
	}
}
func ceilPoints(milli int64) int64 { return (milli + 999) / 1000 }
func currencyOf(body map[string]any) string {
	c := str(body["currency"])
	if c == "" {
		c = defaultCurrency
	}
	validID(c)
	return c
}
func (u *unit) typeFor(currency string) PointType {
	t, ok := pointTypes(u.configuration.apps[u.app])[currency]
	require(ok, 400, "unknown_point_type")
	return t
}

type walletLot = db.AvailableRow

func (u *unit) lots(currency string) []walletLot {
	rows, e := db.New(u.Tx).Available(u.ctx, db.AvailableParams{App: u.app, Member: u.user, Currency: currency})
	check(e)
	if rows == nil {
		return []walletLot{}
	}
	return rows
}
func (u *unit) creditUsed(currency string) int64 {
	var total int64
	check(u.row("select coalesce(sum(credit),0)::bigint from operations where app=$1 and member=$2 and currency=$3 and state in ('held','sent','review','paid')", u.app, u.user, currency).Scan(&total))
	return total
}
func (u *unit) wallet(currency string) gin.H {
	t := u.typeFor(currency)
	lots := u.lots(currency)
	var available int64
	for _, l := range lots {
		available += l.Available
	}
	var frozen, inTransit, debt, creditHeld int64
	check(u.row(`select coalesce(sum(points) filter(where debit_mode='pre' and state in ('held','sent','review') and (kind='order' or parent='')),0)::bigint,
 coalesce(sum(points) filter(where debit_mode='post' and state in ('held','sent','review') and (kind='order' or parent='')),0)::bigint,
 coalesce(sum(credit) filter(where state='paid'),0)::bigint,
 coalesce(sum(credit) filter(where state in ('held','sent','review')),0)::bigint
 from operations where app=$1 and member=$2 and currency=$3`, u.app, u.user, currency).Scan(&frozen, &inTransit, &debt, &creditHeld))
	var balance int64
	check(u.row(`select coalesce(sum(g.amount-coalesce(spent,0)),0)::bigint from grants g left join lateral(select sum(a.qty) spent from allocations a join operations o using(app,id) where a.app=g.app and a.source=g.source and o.state='paid') x on true where g.app=$1 and g.member=$2 and g.currency=$3 and not g.reversed and (g.expires is null or g.expires>now())`, u.app, u.user, currency).Scan(&balance))
	return gin.H{"currency": currency, "name": t.Name, "balance": available - debt - creditHeld, "settled_balance": balance - debt, "available": available - debt - creditHeld, "credit_available": available + t.CreditLimit - debt - creditHeld, "frozen": frozen, "post_pending": inTransit, "debt": debt, "credit_limit": t.CreditLimit, "lots": lots}
}
func (r *request) balance() any {
	var out gin.H
	r.atomic(func(u *unit) {
		currency := r.c.Query("currency")
		if currency == "" {
			currency = defaultCurrency
		}
		out = u.wallet(currency)
		accounts := []gin.H{}
		for id := range pointTypes(u.configuration.apps[u.app]) {
			accounts = append(accounts, u.wallet(id))
		}
		out["accounts"] = accounts
		before := int64(1<<63 - 1)
		if raw := r.c.Query("before"); raw != "" {
			v, e := strconv.ParseInt(raw, 10, 64)
			require(e == nil, 400, "invalid_cursor")
			before = v
		}
		rows, e := db.New(u.Tx).History(u.ctx, db.HistoryParams{App: u.app, Member: u.user, Currency: currency, Seq: before})
		check(e)
		out["events"] = rows
	})
	return out
}
func (u *unit) pin(id, alias string, b billing) {
	u.exec("update operations set currency=$3,debit_mode=$4,billing=$5,alias=$6,config_revision=$7 where app=$1 and id=$2", u.app, id, b.Currency, b.Mode, encoded(b), alias, u.configuration.revision)
}
func (u *unit) resize(id string, b billing, target int64) bool {
	require(target >= 0 && target <= 1000000000, 400, "invalid_points")
	var debt, allocated int64
	check(u.row(`select o.credit,coalesce(sum(a.qty),0)::bigint from operations o left join allocations a using(app,id) where o.app=$1 and o.id=$2 group by o.app,o.id`, u.app, id).Scan(&debt, &allocated))
	delta := target - allocated - debt
	if delta == 0 {
		return true
	}
	if delta < 0 {
		trim := -delta
		take := min(trim, debt)
		debt -= take
		trim -= take
		u.exec("update operations set credit=$3 where app=$1 and id=$2", u.app, id, debt)
		if trim == 0 {
			return true
		}
		rows, e := u.Query(u.ctx, `select a.source,a.qty from allocations a join grants g using(app,source) where a.app=$1 and a.id=$2 order by g.expires desc nulls first,g.source desc`, u.app, id)
		check(e)
		var lots []walletLot
		for rows.Next() {
			var l walletLot
			check(rows.Scan(&l.Source, &l.Available))
			lots = append(lots, l)
		}
		check(rows.Err())
		rows.Close()
		for _, l := range lots {
			q := min(trim, l.Available)
			if q == 0 {
				break
			}
			if q == l.Available {
				u.exec("delete from allocations where app=$1 and id=$2 and source=$3", u.app, id, l.Source)
			} else {
				u.exec("update allocations set qty=qty-$4 where app=$1 and id=$2 and source=$3", u.app, id, l.Source, q)
			}
			trim -= q
		}
		return true
	}
	lots := u.lots(b.Currency)
	var available int64
	for _, l := range lots {
		available += l.Available
	}
	credit := int64(0)
	if b.Mode == "post" {
		credit = max(0, u.typeFor(b.Currency).CreditLimit-u.creditUsed(b.Currency))
	}
	if available+credit < delta {
		return false
	}
	left := delta
	for _, l := range lots {
		q := min(left, l.Available)
		if q <= 0 {
			continue
		}
		u.exec("insert into allocations(app,id,source,qty) values($1,$2,$3,$4) on conflict(app,id,source) do update set qty=allocations.qty+excluded.qty", u.app, id, l.Source, q)
		left -= q
	}
	if left > 0 {
		u.exec("update operations set credit=credit+$3 where app=$1 and id=$2", u.app, id, left)
	}
	return true
}
func (u *unit) fundCredit(currency, source string, amount int64) {
	rows, e := u.Query(u.ctx, `select id,credit from operations where app=$1 and member=$2 and currency=$3 and state in ('held','sent','review','paid') and credit>0 order by (state='paid') desc,created,id`, u.app, u.user, currency)
	check(e)
	var debts []walletLot
	for rows.Next() {
		var d walletLot
		check(rows.Scan(&d.Source, &d.Available))
		debts = append(debts, d)
	}
	check(rows.Err())
	rows.Close()
	for _, d := range debts {
		qty := min(amount, d.Available)
		if qty == 0 {
			break
		}
		u.exec("insert into allocations(app,id,source,qty) values($1,$2,$3,$4)", u.app, d.Source, source, qty)
		u.exec("update operations set credit=credit-$3 where app=$1 and id=$2", u.app, d.Source, qty)
		amount -= qty
	}
}
func (u *unit) hold(b billing, n int64) {
	require(u.resize(u.id, b, n), 402, "insufficient_points")
	u.mark(u.id, "held", n)
}
func (u *unit) complete(id string, b billing, due int64) string {
	u.exec("update operations set due=$3 where app=$1 and id=$2", u.app, id, due)
	var held int64
	check(u.row("select points from operations where app=$1 and id=$2", u.app, id).Scan(&held))
	// Never exceed the original budget without an explicit new authorization.
	if due <= held && u.resize(id, b, due) {
		u.mark(id, "paid", due)
		return "paid"
	}
	u.mark(id, "review", held)
	return "review"
}
func specOf(kind string, body map[string]any) string {
	if kind == "image" {
		return strings.ToLower(str(body["size"]))
	}
	if kind == "video" {
		return strings.ToLower(str(body["resolution"]))
	}
	if kind == "speech" {
		return str(body["response_format"])
	}
	return ""
}
