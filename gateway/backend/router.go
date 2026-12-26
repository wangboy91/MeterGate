package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	admissions [128]chan struct{}
	writers    chan struct{}
	logQueue   chan logEntry
	sessions   sessionCache
	textNode   string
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
	Policy
	boundUser, boundFeature string
	app                     string
	keyID                   string
	features, aliases       []string
	native                  bool
}
type request struct {
	textContext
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
	for i := range s.admissions {
		s.admissions[i] = make(chan struct{}, 1)
	}
	s.writers = make(chan struct{}, max(1, int(s.pool.Config().MaxConns)-2))
	s.loginSlots = make(chan struct{}, 1)
	s.media = make(chan struct{}, 1)
	s.slots = make(chan struct{}, envLimit("MG_TEXT_SLOTS", 8, 1, 4096))
	if s.client == nil {
		s.client = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	g := gin.New()
	if s.textNode == "" {
		s.audit(g)
		s.adminRoutes(g)
		g.GET("/v1/models", s.publicModels)
		g.POST("/v1/token", s.exchange)
	}
	g.GET("/health", func(c *gin.Context) {
		if err := s.pool.Ping(c.Request.Context()); err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusOK)
	})
	handle := func(fn func(*request) any) gin.HandlerFunc {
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
			snapshot := s.callConfiguration(c.Request.Context())
			who := snapshot.authenticate(c)
			expectedApp := c.GetHeader("X-MeterGate-Application")
			require(expectedApp == "" || expectedApp == who.app, 403, "application_denied")
			c.Header("Cache-Control", "no-store")
			r := &request{Server: s, configuration: snapshot, caller: who, c: c, app: who.app, user: c.GetHeader("X-External-User-Id"), id: c.GetHeader("Idempotency-Key"), feature: c.GetHeader("X-Feature-Code")}
			r.bindIdentity()
			require(valid.MatchString(r.user), 400, "invalid_member")
			if c.Request.Method == "POST" {
				require(valid.MatchString(r.id), 400, "invalid_id")
				c.Header("X-Request-Id", r.id)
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
	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models/:action", "/v1/models/:action"} {
		g.POST(path, handle((*request).call))
	}
	g.GET("/v1/requests/:id", handle((*request).status))
	g.POST("/v1/requests/:id/close", handle((*request).status))
	if s.textNode != "" {
		return g
	}
	g.POST("/v1/assets", handle((*request).upload))
	g.GET("/v1/assets/:id", handle((*request).download))
	g.GET("/v1/tasks/:id", handle((*request).task))
	g.POST("/native/:supplier/*provider_path", handle((*request).nativeCall))
	g.GET("/native/:supplier/*provider_path", handle((*request).nativeQuery))
	g.POST("/v1/images/generations", handle((*request).generateMedia))
	g.POST("/v1/videos/generations", handle((*request).generateMedia))
	g.POST("/v1/tasks/:id/cancel", handle((*request).cancelMedia))
	for _, path := range []string{"speech", "transcriptions"} {
		g.POST("/v1/audio/"+path, handle((*request).audio))
	}
	return g
}
