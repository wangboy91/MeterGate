package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	defer func() {
		if err := recover(); err != nil {
			if p, ok := err.(problem); ok {
				log.Fatal(p.msg)
			}
			log.Fatalf("startup failure (%T), verify config and database", err)
		}
	}()
	require(os.Getenv("DATABASE_URL") != "", 500, "missing_database_url")
	gin.SetMode(gin.ReleaseMode)
	s := Server{textNode: os.Getenv("MG_TEXT_NODE")}
	require(s.textNode == "" || valid.MatchString(s.textNode), 500, "invalid_text_node")
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	check(e)
	cfg.MaxConns = int32(envLimit("MG_DB_CONNECTIONS", 5, 3, 512))
	s.pool, e = pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer s.pool.Close()
	check(s.pool.Ping(ctx))
	var ready bool
	check(s.pool.QueryRow(ctx, "select to_regclass('daily_budget') is not null and exists (select 1 from pg_trigger where tgrelid='attempts'::regclass and tgname='budget_delta' and tgenabled in ('O','A'))").Scan(&ready))
	require(ready, 500, "apply_002_text_nodes_sql")
	guard, e := s.pool.Acquire(ctx)
	check(e)
	defer guard.Release()
	require(claimNode(ctx, guard, s.textNode), 500, "instance_running")
	s.logQueue = make(chan logEntry, 1024)
	handler := s.router()
	s.recoverOwned(ctx)
	if s.textNode == "" {
		go cleanup()
		go s.cleanupLogs()
		go s.mediaWorker()
	}
	go s.flushLogs()
	go s.monitorText()
	go watchGuard(guard)
	listen := os.Getenv("MG_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:8080"
	}
	h := http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 330 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(h.ListenAndServe())
}

const recoverSQL = `update requests set state='review' where execution_node='' and state='running' and not exists(select 1 from media_jobs j where j.app=requests.app and j.id=requests.id and j.state in ('running','queued','cancel_requested')); update media_jobs set state='review' where state='submitting'`

func envLimit(key string, fallback, low, high int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	require(err == nil && n >= low && n <= high, 500, "invalid_"+key)
	return n
}

// A stable name owns recovery of only its own incomplete requests. Use
// PostgreSQL's two-int key space to keep text workers separate from primary.
func claimNode(ctx context.Context, c *pgxpool.Conn, node string) bool {
	var locked bool
	if node == "" {
		check(c.QueryRow(ctx, "select pg_try_advisory_lock(197819730)").Scan(&locked))
	} else {
		check(c.QueryRow(ctx, "select pg_try_advisory_lock(197819732,hashtext($1))", node).Scan(&locked))
	}
	return locked
}
func watchGuard(c *pgxpool.Conn) {
	for {
		time.Sleep(3 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := c.Conn().Ping(ctx)
		cancel()
		if err != nil {
			log.Fatal("lost gateway instance lock connection")
		}
	}
}
func (s *Server) recoverOwned(ctx context.Context) {
	if s.textNode == "" {
		_, err := s.pool.Exec(ctx, recoverSQL)
		check(err)
		return
	}
	_, err := s.pool.Exec(ctx, "update requests set state='review' where execution_node=$1 and state='running' and modality='chat'", s.textNode)
	check(err)
}
