package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type administrator struct {
	Username, Role, App  string
	Disabled, MustChange bool
}

func strongPassword(p string) bool { return len(p) >= 10 && len(p) <= 72 }
func passwordHash(p string) string {
	require(strongPassword(p), 400, "password_length_10_72")
	b, e := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	check(e)
	return string(b)
}
func (s *Server) bootstrapAdmin() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	name := os.Getenv("MG_ADMIN_USER")
	if name == "" {
		name = "admin"
	}
	var count int
	check(s.pool.QueryRow(ctx, "select count(*) from admin_accounts").Scan(&count))
	if count > 0 {
		return
	}
	p := os.Getenv("MG_ADMIN_PASSWORD")
	if p == "" {
		return
	}
	validID(name)
	_, e := s.pool.Exec(ctx, "insert into admin_accounts(username,password_hash,role,must_change) values($1,$2,'platform',true)", name, passwordHash(p))
	check(e)
}
func adminGuard(c *gin.Context) {
	if err := recover(); err != nil {
		p, ok := err.(problem)
		if !ok {
			log.Printf("admin error: %T", err)
			p = problem{503, "unavailable"}
		}
		c.AbortWithStatusJSON(p.code, gin.H{"error": p.msg})
	}
}
func adminBody(c *gin.Context, out any) {
	require(strings.HasPrefix(c.GetHeader("Content-Type"), "application/json"), 415, "json_required")
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10))
	d.DisallowUnknownFields()
	require(d.Decode(out) == nil && d.Decode(new(any)) == io.EOF, 400, "invalid_body")
}
func sessionCookie(c *gin.Context, token string, max int) {
	secure := c.Request.TLS != nil || os.Getenv("MG_SECURE_COOKIE") == "1"
	http.SetCookie(c.Writer, &http.Cookie{Name: "mg_admin", Value: token, Path: "/admin", MaxAge: max, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}
func (s *Server) login(c *gin.Context) {
	var input struct{ Username, Password string }
	adminBody(c, &input)
	require(valid.MatchString(input.Username) && len(input.Password) <= 72, 401, "invalid_login")
	s.loginMu.Lock()
	if time.Since(s.loginWindow) >= time.Minute {
		s.loginWindow = time.Now()
		s.loginCount = 0
	}
	s.loginCount++
	limited := s.loginCount > 30
	s.loginMu.Unlock()
	require(!limited, 429, "login_rate_limit")
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		panic(problem{429, "login_busy"})
	}
	ctx := c.Request.Context()
	var hash string
	var a administrator
	err := s.pool.QueryRow(ctx, "select username,password_hash,role,app,disabled,must_change from admin_accounts where username=$1", input.Username).Scan(&a.Username, &hash, &a.Role, &a.App, &a.Disabled, &a.MustChange)
	if err != nil && err != pgx.ErrNoRows {
		check(err)
	}
	if err == pgx.ErrNoRows {
		hash = "$2a$10$7EqJtq98hPqEX7fNZaFWoO5c2r8Kxczx6YcBh2sJxc8L2kXj5h4QW"
	}
	ok := bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) == nil
	require(err == nil && ok && !a.Disabled, 401, "invalid_login")
	_, e := s.pool.Exec(ctx, "delete from admin_sessions where expires<=now()")
	check(e)
	token := randomToken()
	_, e = s.pool.Exec(ctx, "insert into admin_sessions(token_hash,username,expires) select $1,username,now()+interval '8 hours' from admin_accounts where username=$2 and password_hash=$3 and not disabled", digestToken(token), a.Username, hash)
	check(e)
	sessionCookie(c, token, 8*60*60)
	c.JSON(200, a)
}
func (s *Server) session(c *gin.Context) administrator {
	token, e := c.Cookie("mg_admin")
	require(e == nil && len(token) == 43, 401, "login_required")
	var a administrator
	e = s.pool.QueryRow(c.Request.Context(), `select a.username,a.role,a.app,a.disabled,a.must_change
 from admin_accounts a join admin_sessions s using(username)
 where s.token_hash=$1 and s.expires>now() and not a.disabled`, digestToken(token)).Scan(&a.Username, &a.Role, &a.App, &a.Disabled, &a.MustChange)
	require(e != pgx.ErrNoRows, 401, "login_required")
	check(e)
	return a
}
func (a administrator) platform() { require(a.Role == "platform", 403, "platform_required") }
func (a administrator) access(app string) {
	require(a.Role == "platform" || a.App == app, 403, "application_denied")
}
func (s *Server) adminRoutes(g *gin.Engine) {
	s.bootstrapAdmin()
	rg := g.Group("/admin")
	rg.Use(func(c *gin.Context) {
		defer adminGuard(c)
		c.Header("Cache-Control", "no-store")
		if c.Request.Method != "GET" && c.Request.Method != "HEAD" {
			if origin := c.GetHeader("Origin"); origin != "" {
				u, e := url.Parse(origin)
				require(e == nil && strings.EqualFold(u.Host, c.Request.Host) && has([]string{"http", "https"}, u.Scheme), 403, "origin_denied")
			}
		}
		c.Next()
	})
	rg.POST("/login", s.login)
	rg.POST("/logout", func(c *gin.Context) {
		if token, e := c.Cookie("mg_admin"); e == nil {
			_, e = s.pool.Exec(c.Request.Context(), "delete from admin_sessions where token_hash=$1", digestToken(token))
			check(e)
		}
		sessionCookie(c, "", -1)
		c.JSON(200, gin.H{"ok": true})
	})
	rg.GET("/me", func(c *gin.Context) { c.JSON(200, s.session(c)) })
	rg.POST("/password", s.changePassword)
	protected := rg.Group("")
	protected.Use(func(c *gin.Context) {
		a := s.session(c)
		require(!a.MustChange, 403, "password_change_required")
		c.Set("admin", a)
		c.Next()
	})
	protected.GET("/configuration", s.configurationView)
	protected.PUT("/platform/:section/:id", s.platformSave)
	protected.PUT("/apps/:app/features/:id", s.featureSave)
	protected.POST("/apps/:app/features/:id/quote", s.adminQuote)
	protected.PUT("/apps/:app/point-types/:id", s.savePointType)
	protected.POST("/apps/:app/reconcile/:id", s.reconcile)
	protected.POST("/apps/:app/attempts/:id/cost", s.reconcileCost)
	protected.PUT("/apps/:app/routes/:id", s.routeSave)
	protected.POST("/apps/:app/keys", s.createAppKey)
	protected.PUT("/apps/:app/keys/:id", s.updateAppKey)
	protected.GET("/administrators", s.listAdministrators)
	protected.PUT("/administrators/:id", s.saveAdministrator)
	protected.GET("/activity", s.activity)
	protected.GET("/overview", s.overview)
	protected.GET("/apps/:app/records/:kind", s.records)
	protected.GET("/apps/:app/requests/:id", s.adminRequestDetail)
	protected.GET("/apps/:app/tasks/:id", s.adminTask)
	protected.GET("/apps/:app/orders/:id", s.adminOrderDetail)
	protected.POST("/apps/:app/orders/:action", s.adminOrderChange)
	protected.POST("/apps/:app/tasks/:id/cancel", s.adminTaskCancel)
	protected.PUT("/apps/:app/log-policy", s.saveLogPolicy)
	protected.GET("/apps/:app/logs/:id", s.logDetail)
	protected.GET("/apps/:app/wallet/:member", s.adminWallet)
	protected.POST("/apps/:app/wallet/:member/:action", s.adminWalletChange)
}
func currentAdmin(c *gin.Context) administrator { return c.MustGet("admin").(administrator) }
func (s *Server) changePassword(c *gin.Context) {
	a := s.session(c)
	var input struct{ Current, Password string }
	adminBody(c, &input)
	require(input.Current != input.Password, 400, "new_password_required")
	ctx := c.Request.Context()
	tx, e := s.pool.Begin(ctx)
	check(e)
	defer tx.Rollback(ctx)
	var old string
	check(tx.QueryRow(ctx, "select password_hash from admin_accounts where username=$1 for update", a.Username).Scan(&old))
	require(bcrypt.CompareHashAndPassword([]byte(old), []byte(input.Current)) == nil, 401, "invalid_password")
	_, e = tx.Exec(ctx, "update admin_accounts set password_hash=$2,must_change=false where username=$1", a.Username, passwordHash(input.Password))
	check(e)
	token := randomToken()
	_, e = tx.Exec(ctx, "delete from admin_sessions where username=$1", a.Username)
	check(e)
	_, e = tx.Exec(ctx, "insert into admin_sessions values($1,$2,now()+interval '8 hours')", digestToken(token), a.Username)
	check(e)
	_, e = tx.Exec(ctx, "insert into config_audit(actor,action,target) values($1,'password.change',$1)", a.Username)
	check(e)
	check(tx.Commit(ctx))
	sessionCookie(c, token, 28800)
	c.JSON(200, gin.H{"ok": true})
}
func (s *Server) listAdministrators(c *gin.Context) {
	currentAdmin(c).platform()
	rows, e := s.pool.Query(c.Request.Context(), "select username,role,app,disabled,must_change from admin_accounts order by username")
	check(e)
	defer rows.Close()
	out := []administrator{}
	for rows.Next() {
		var a administrator
		check(rows.Scan(&a.Username, &a.Role, &a.App, &a.Disabled, &a.MustChange))
		out = append(out, a)
	}
	check(rows.Err())
	c.JSON(200, out)
}
func (s *Server) saveAdministrator(c *gin.Context) {
	actor := currentAdmin(c)
	actor.platform()
	id := c.Param("id")
	validID(id)
	require(id != actor.Username, 400, "use_self_password")
	var in struct {
		Role, App, Password string
		Disabled            bool
	}
	adminBody(c, &in)
	require(has([]string{"platform", "application"}, in.Role), 400, "invalid_role")
	if in.Role == "application" {
		_, ok := s.state.Load().document.Apps[in.App]
		require(ok, 400, "unknown_application")
	} else {
		in.App = ""
	}
	ctx := c.Request.Context()
	tx, e := s.pool.Begin(ctx)
	check(e)
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, "select pg_advisory_xact_lock(197819731)")
	check(e)
	var enabled bool
	check(tx.QueryRow(ctx, "select exists(select 1 from admin_accounts where username=$1 and role='platform' and not disabled and not must_change)", actor.Username).Scan(&enabled))
	require(enabled, 403, "platform_required")
	var hash string
	var mustChange bool
	e = tx.QueryRow(ctx, "select password_hash,must_change from admin_accounts where username=$1 for update", id).Scan(&hash, &mustChange)
	if e != pgx.ErrNoRows {
		check(e)
	}
	if in.Password != "" {
		hash = passwordHash(in.Password)
		mustChange = true
	}
	require(hash != "", 400, "password_required")
	_, e = tx.Exec(ctx, `insert into admin_accounts(username,password_hash,role,app,disabled,must_change) values($1,$2,$3,$4,$5,$6)
 on conflict(username) do update set password_hash=excluded.password_hash,role=excluded.role,app=excluded.app,disabled=excluded.disabled,must_change=excluded.must_change`, id, hash, in.Role, in.App, in.Disabled, mustChange)
	check(e)
	_, e = tx.Exec(ctx, "delete from admin_sessions where username=$1", id)
	check(e)
	_, e = tx.Exec(ctx, "insert into config_audit(actor,app,action,target) values($1,$2,'administrator.save',$3)", actor.Username, in.App, id)
	check(e)
	check(tx.Commit(ctx))
	c.JSON(200, gin.H{"ok": true})
}
