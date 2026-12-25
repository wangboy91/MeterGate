package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type unit struct {
	pgx.Tx
	ctx context.Context
	*request
}

func (r *request) atomic(fn func(*unit)) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, e := r.pool.Begin(ctx)
	check(e)
	defer tx.Rollback(ctx)
	u := &unit{tx, ctx, r}
	// Serialize short mutations per application, including daily budget checks.
	u.exec("select pg_advisory_xact_lock(hashtextextended($1,0))", r.app)
	fn(u)
	check(tx.Commit(ctx))
}
func (u *unit) exec(q string, a ...any)        { _, e := u.Exec(u.ctx, q, a...); check(e) }
func (u *unit) row(q string, a ...any) pgx.Row { return u.QueryRow(u.ctx, q, a...) }
