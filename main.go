package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"metergate/db"
)

type Feature struct {
	Price, PerK, Daily int64
	Required           []string
	Limit              int
	Order              bool
	Lane               string
	Routes             map[string][]string
}
type App struct {
	KeyEnv, FinanceEnv string
	Daily, UserDaily   int64
	Limit, UserLimit   int
	Features           map[string]Feature
}
type Provider struct {
	URL, KeyEnv, Model, Lane, Kind string
	Cap, Input, Output             int64
	Voices                         map[string]string
}
type Config struct {
	Apps      map[string]App
	Providers map[string]Provider
}
type Server struct {
	Config
	pool     *pgxpool.Pool
	keys     map[[32]byte]identity
	slots    chan struct{}
	media    chan struct{}
	client   *http.Client
	cooldown sync.Map
}
type identity struct {
	app     string
	finance bool
}
type request struct {
	*Server
	release                func()
	c                      *gin.Context
	app, user, id, feature string
	body                   map[string]any
}
type problem struct {
	code int
	msg  string
}

func require(ok bool, status int, msg string) {
	if !ok {
		panic(problem{status, msg})
	}
}
func check(err error) {
	if err != nil {
		panic(err)
	}
}

var valid = regexp.MustCompile("^[a-zA-Z0-9_.:@-]{1,128}$")

func str(x any) string { v, _ := x.(string); return v }
func integer(x any) int64 {
	v, ok := x.(json.Number)
	n, err := v.Int64()
	require(ok && err == nil && n >= 0 && n <= 1000000000, 400, "invalid_quantity")
	return n
}
func encoded(x any) []byte { b, e := json.Marshal(x); check(e); return b }
func (s *Server) router() *gin.Engine {
	s.keys = map[[32]byte]identity{}
	for name, a := range s.Apps {
		require(valid.MatchString(name) && a.Limit > 0 && a.UserLimit > 0, 500, "invalid_app")
		for role, k := range []string{a.KeyEnv, a.FinanceEnv} {
			secret := os.Getenv(k)
			h := sha256.Sum256([]byte(secret))
			_, exists := s.keys[h]
			require(len(secret) >= 32 && !exists, 500, "missing_or_duplicate_key")
			s.keys[h] = identity{name, role == 1}
		}
		for _, f := range a.Features {
			require(f.Price >= 0 && f.Price <= 1000000000 && f.PerK >= 0 && f.PerK <= 1000000 && f.Limit > 0 && (!f.Order || f.PerK == 0), 500, "invalid_feature")
			for _, ids := range f.Routes {
				for _, id := range ids {
					p, ok := s.Providers[id]
					require(ok && (p.Lane != "paid" || p.Input+p.Output > 0) && p.Lane == f.Lane && (p.Lane == "free" || p.Lane == "pass" || p.Lane == "paid") && p.Cap > 0 && p.Cap <= 1000000000000 && p.Input >= 0 && p.Output >= 0 && p.Input <= 1000000 && p.Output <= 1000000 && strings.HasPrefix(p.URL, "https://"), 500, "invalid_route")
				}
			}
		}
	}
	lanes := map[[32]byte]string{}
	for _, p := range s.Providers {
		secret := os.Getenv(p.KeyEnv)
		if secret == "" {
			continue
		}
		h := sha256.Sum256([]byte(secret))
		_, used := s.keys[h]
		require(!used && secret != os.Getenv("MG_AUDIT") && (lanes[h] == "" || lanes[h] == p.Lane), 500, "unsafe_credential_reuse")
		lanes[h] = p.Lane
	}
	s.media = make(chan struct{}, 1)
	s.slots = make(chan struct{}, 8)
	if s.client == nil {
		s.client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	g := gin.New()
	s.audit(g)
	g.GET("/health", func(c *gin.Context) { c.Status(200) })
	handle := func(fin bool, fn func(*request) any) gin.HandlerFunc {
		return func(c *gin.Context) {
			defer func() {
				if err := recover(); err != nil {
					p, ok := err.(problem)
					if !ok {
						log.Printf("request failed: %T", err)
						p = problem{503, "unavailable"}
					}
					c.JSON(p.code, gin.H{"error": p.msg})
				}
			}()
			auth, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
			who, found := s.keys[sha256.Sum256([]byte(auth))]
			require(ok && found && who.finance == fin, 403, "forbidden")
			c.Header("Cache-Control", "no-store")
			r := &request{s, nil, c, who.app, c.GetHeader("X-External-User-Id"), c.GetHeader("Idempotency-Key"), c.GetHeader("X-Feature-Code"), nil}
			require(valid.MatchString(r.user), 400, "invalid_member")
			if c.Request.Method == "POST" {
				require(valid.MatchString(r.id), 400, "invalid_id")
				d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
				d.UseNumber()
				require(d.Decode(&r.body) == nil && r.body != nil && d.Decode(new(any)) == io.EOF, 400, "invalid_body")
			}
			out := fn(r)
			if !c.Writer.Written() {
				c.JSON(c.Writer.Status(), out)
			}
		}
	}
	g.GET("/v1/wallet", handle(true, (*request).balance))
	for _, path := range []string{"grants", "reversals", "refunds"} {
		g.POST("/v1/"+path, handle(true, (*request).finance))
	}
	g.POST("/v1/orders", handle(false, (*request).startOrder))
	g.POST("/v1/orders/finish", handle(false, (*request).finishOrder))
	g.POST("/v1/chat/completions", handle(false, (*request).call))
	g.POST("/v1/assets", handle(false, (*request).upload))
	g.GET("/v1/assets/:id", handle(false, (*request).download))
	g.GET("/v1/tasks/:id", handle(false, (*request).task))
	for _, path := range []string{"speech", "transcriptions"} {
		g.POST("/v1/audio/"+path, handle(false, (*request).audio))
	}
	return g
}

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
func (u *unit) lots() []db.AvailableRow {
	rows, e := db.New(u.Tx).Available(u.ctx, db.AvailableParams{App: u.app, Member: u.user})
	check(e)
	return rows
}
func (r *request) balance() any {
	var out gin.H
	r.atomic(func(u *unit) {
		lots := u.lots()
		var n int64
		for _, l := range lots {
			n += l.Available
		}
		before := int64(1<<63 - 1)
		if b := r.c.Query("before"); b != "" {
			var err error
			before, err = strconv.ParseInt(b, 10, 64)
			require(err == nil, 400, "invalid_cursor")
		}
		rows, e := db.New(u.Tx).History(u.ctx, db.HistoryParams{App: u.app, Member: u.user, Seq: before})
		check(e)
		out = gin.H{"balance": n, "lots": lots, "events": rows}
	})
	return out
}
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
	var s Server
	b, e := os.ReadFile("config.json")
	check(e)
	check(json.Unmarshal(b, &s.Config))
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	check(e)
	cfg.MaxConns = 5
	s.pool, e = pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer s.pool.Close()
	check(s.pool.Ping(ctx))
	guard, e := s.pool.Acquire(ctx)
	check(e)
	defer guard.Release()
	var locked bool
	check(guard.QueryRow(ctx, "select pg_try_advisory_lock(197819730)").Scan(&locked))
	require(locked, 500, "instance_running")
	handler := s.router()
	_, e = s.pool.Exec(ctx, recoverSQL)
	check(e)
	go cleanup()
	h := http.Server{Addr: "127.0.0.1:8080", Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 220 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(h.ListenAndServe())
}

const recoverSQL = "update operations set state='review' where state='sent'"
