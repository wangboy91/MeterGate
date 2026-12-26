package main

import (
	"context"
	"hash/maphash"
	"time"

	"github.com/jackc/pgx/v5"
)

type unit struct {
	pgx.Tx
	ctx context.Context
	*request
}

// Admissions on the same application queue locally before acquiring a
// connection. Cross-process policy enforcement remains in PostgreSQL.
var admissionSeed = maphash.MakeSeed()

func (r *request) start(fn func(*unit)) {
	lane := r.admissions[maphash.String(admissionSeed, r.app)%uint64(len(r.admissions))]
	ctx, cancel := context.WithTimeout(r.c.Request.Context(), 350*time.Millisecond)
	defer cancel()
	select {
	case lane <- struct{}{}:
		defer func() { <-lane }()
	case <-ctx.Done():
		panic(problem{429, "busy"})
	}
	select {
	case r.writers <- struct{}{}:
		defer func() { <-r.writers }()
	case <-ctx.Done():
		panic(problem{429, "busy"})
	}
	r.transaction(fn)
}

func (u *unit) lockBudget() {
	u.exec("select pg_advisory_xact_lock(hashtextextended($1,0))", u.app)
}

// Administrative corrections, fallback attempts and media state transitions
// still coordinate with admissions. Normal text completion only releases quota.
func (r *request) atomic(fn func(*unit)) {
	r.transaction(func(u *unit) { u.lockBudget(); fn(u) })
}
func (r *request) transaction(fn func(*unit)) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, e := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	check(e)
	defer tx.Rollback(context.Background())
	fn(&unit{tx, ctx, r})
	check(tx.Commit(ctx))
}
func (u *unit) exec(q string, a ...any)        { _, e := u.Exec(u.ctx, q, a...); check(e) }
func (u *unit) row(q string, a ...any) pgx.Row { return u.QueryRow(u.ctx, q, a...) }
