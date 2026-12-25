package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"pointdesk"

	"github.com/jackc/pgx/v5/pgxpool"
)

type M = map[string]any
type server struct {
	pool     *pgxpool.Pool
	mu       sync.Mutex
	attempts int
	window   time.Time
}

func main() {
	if os.Getenv("POINTS_DATABASE_URL") == "" {
		log.Fatal("set POINTS_DATABASE_URL")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, os.Getenv("POINTS_DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer pool.Close()
	if e = ensureSchema(ctx, pool); e != nil {
		log.Fatal(e)
	}
	s := &server{pool: pool}
	if err := s.bootstrap(ctx, os.Getenv("POINTS_ADMIN_PASSWORD")); err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("POINTS_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:18181"
	}
	fmt.Println("PointDesk", addr)
	srv := http.Server{Addr: addr, Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// Serialize first boot when several replicas start against an empty database.
func ensureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "select pg_advisory_xact_lock(197819740)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, pointdesk.Schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
