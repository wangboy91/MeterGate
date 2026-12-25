package main

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type unit struct {
	ctx        context.Context
	tx         pgx.Tx
	app, actor string
}

func (u *unit) row(sql string, args ...any) pgx.Row { return u.tx.QueryRow(u.ctx, sql, args...) }
func (u *unit) exec(sql string, args ...any)        { _, e := u.tx.Exec(u.ctx, sql, args...); check(e) }
func (u *unit) number(sql string, args ...any) int64 {
	var n int64
	check(u.row(sql, args...).Scan(&n))
	return n
}

func (s *server) write(ctx context.Context, app, actor, scope, action, nonce string, v command) (M, bool) {
	replay := false
	tx, e := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	check(e)
	defer tx.Rollback(context.Background())
	u := unit{ctx: ctx, tx: tx, app: app, actor: actor}
	var locked string
	var out M
	switch action {
	case "keys", "revoke", "currencies", "plans":
		must(scope == "admin", 403, "需要管理权限")
		check(u.row("select id from applications where id=$1 for update", app).Scan(&locked))
		out = u.configure(action, v)
	default:
		funding := action == "grant" || action == "reverse"
		must(scope == "admin" || scope == "all" || funding && scope == "fund" || !funding && scope == "spend", 403, "当前密钥无操作权限")
		nonce = id(nonce)
		// Rule changes exclude business writes. Shared readers can operate
		// independently, even when routed to different processes.
		check(u.row("select id from applications where id=$1 for share", app).Scan(&locked))
		// Always lock the application-wide receipt before the member. Separate
		// namespaces prevent lock-order inversions even on a hash collision.
		u.lock(1, nonce)
		hash := digest(string(encode([]any{action, v})))
		var old string
		e := u.row("select digest,result from receipts where app=$1 and id=$2", app, nonce).Scan(&old, &out)
		if e == nil {
			must(old == hash, 409, "幂等键已被其他参数使用")
			replay = true
		} else {
			if e != pgx.ErrNoRows {
				check(e)
			}
			u.lockMember(action, v)
			out = u.apply(action, v)
			u.exec("insert into receipts(app,id,digest,result) values($1,$2,$3,$4)", app, nonce, hash, encode(out))
		}
	}
	check(tx.Commit(ctx))
	return out, replay
}

func (u *unit) lock(namespace int32, key string) {
	u.exec("select pg_advisory_xact_lock($1::int, hashtext($2))", namespace, u.app+"/"+key)
}

// A member owns all their currencies. Never lock a caller-supplied member
// for existing objects. Ownership is immutable; apply rereads mutable state
// after the lock using a fresh READ COMMITTED snapshot.
func (u *unit) lockMember(action string, v command) {
	var member string
	switch action {
	case "grant", "open", "charge":
		member = id(v.Member)
	case "reverse":
		check(u.row("select member from lots where app=$1 and id=$2", u.app, id(v.ID)).Scan(&member))
	case "increase", "item", "settle", "cancel", "refund":
		check(u.row("select member from orders where app=$1 and id=$2", u.app, id(v.Order)).Scan(&member))
	default:
		panic(fault{404, "操作不存在"})
	}
	u.lock(2, member)
}
