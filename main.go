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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Feature struct {
	Price, PerK, Daily  int64
	Required            []string
	Currency, DebitMode string
	Rates               []Rate
	Name                string
	Disabled            bool
	Limit               int
	Order               bool
	Lane                string
	Routes              map[string][]string
}
type App struct {
	KeyEnv, FinanceEnv string
	Daily, UserDaily   int64
	Limit, UserLimit   int
	Features           map[string]Feature
	Name               string
	Disabled           bool
	Grants             []string
	Keys               map[string]AccessKey
	LogPolicy          LogPolicy
	LogRules           []LogRule
	PointTypes         map[string]PointType
	AssetHosts         []string
	NativeSuppliers    []string
}
type Provider struct {
	URL, KeyEnv, Model, Lane, Kind       string
	Cap, Input, Output                   int64
	Voices                               map[string]string
	Name, Supplier, Protocol, Path       string
	Disabled                             bool
	QueryPath, ResourceID                string
	CostUnit                             string
	Sizes, Resolutions, Aspects, Formats []string
	Durations                            []int64
	MaxCount                             int64
	ReferenceImages, AudioControl        bool
	secret                               string
}
type Config struct {
	Apps      map[string]App
	Providers map[string]Provider
	Suppliers map[string]Supplier
	Aliases   map[string]Alias
}
type Server struct {
	Config
	pool        *pgxpool.Pool
	state       atomic.Pointer[runtimeConfig]
	configMu    sync.Mutex
	loginSlots  chan struct{}
	loginMu     sync.Mutex
	loginWindow time.Time
	loginCount  int
	slots       chan struct{}
	media       chan struct{}
	client      *http.Client
	cooldown    sync.Map
}
type identity struct {
	app               string
	finance           bool
	keyID             string
	features, aliases []string
	native            bool
}
type request struct {
	*Server
	configuration          *runtimeConfig
	caller                 identity
	adminActor             string
	release                func()
	c                      *gin.Context
	app, user, id, feature string
	body                   map[string]any
	nativeBody             map[string]any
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
	if s.state.Load() == nil {
		s.loadConfiguration()
	}
	s.loginSlots = make(chan struct{}, 1)
	s.media = make(chan struct{}, 1)
	s.slots = make(chan struct{}, 8)
	if s.client == nil {
		s.client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	g := gin.New()
	s.audit(g)
	s.adminRoutes(g)
	g.GET("/v1/models", s.publicModels)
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
					if !c.Writer.Written() {
						c.JSON(p.code, gin.H{"error": p.msg})
					}
				}
			}()
			auth, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
			snapshot := s.state.Load()
			who, found := snapshot.keys[sha256.Sum256([]byte(auth))]
			require(ok && found && who.finance == fin, 403, "forbidden")
			expectedApp := c.GetHeader("X-MeterGate-Application")
			require(expectedApp == "" || expectedApp == who.app, 403, "application_denied")
			c.Header("Cache-Control", "no-store")
			r := &request{Server: s, configuration: snapshot, caller: who, c: c, app: who.app, user: c.GetHeader("X-External-User-Id"), id: c.GetHeader("Idempotency-Key"), feature: c.GetHeader("X-Feature-Code")}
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
	g.POST("/v1/orders/budget", handle(false, (*request).increaseOrder))
	g.POST("/v1/orders/items", handle(false, (*request).businessItem))
	g.POST("/v1/settlements", handle(true, (*request).settlements))
	g.GET("/v1/orders/:id", handle(false, (*request).orderDetail))
	g.POST("/v1/chat/completions", handle(false, (*request).call))
	g.POST("/v1/assets", handle(false, (*request).upload))
	g.GET("/v1/assets/:id", handle(false, (*request).download))
	g.GET("/v1/tasks/:id", handle(false, (*request).task))
	g.POST("/native/:supplier/*provider_path", handle(false, (*request).nativeCall))
	g.GET("/native/:supplier/*provider_path", handle(false, (*request).nativeQuery))
	g.POST("/v1/images/generations", handle(false, (*request).generateMedia))
	g.POST("/v1/videos/generations", handle(false, (*request).generateMedia))
	g.POST("/v1/tasks/:id/cancel", handle(false, (*request).cancelMedia))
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
	go s.cleanupLogs()
	go s.mediaWorker()
	listen := os.Getenv("MG_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:8080"
	}
	h := http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 330 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(h.ListenAndServe())
}

const recoverSQL = `update operations set state='review' where state='sent' and not exists(select 1 from media_jobs j where j.app=operations.app and j.id=operations.id and j.state in ('running','queued','cancel_requested')); update media_jobs set state='review' where state='submitting'`
