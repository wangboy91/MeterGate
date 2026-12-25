package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

type administrator struct {
	Username   string `json:"username"`
	Role       string `json:"role"`
	App        string `json:"app"`
	MustChange bool   `json:"must_change"`
}

func (a administrator) platform() { must(a.Role == "platform", 403, "需要平台管理员权限") }

func token() string {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	check(err)
	return base64.RawURLEncoding.EncodeToString(b)
}
func digest(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }

func passwordHash(password string) (string, error) {
	if len(password) < 12 || len(password) > 72 {
		return "", errors.New("管理密码长度须为 12 至 72 字节")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

// The environment only supplies a credential for the first platform account.
// Restarts must never reset an administrator's changed password.
func (s *server) bootstrap(ctx context.Context, password string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, "select exists(select 1 from admin_accounts)").Scan(&exists); err != nil || exists {
		return err
	}
	hash, err := passwordHash(password)
	if err != nil {
		return errors.New("set POINTS_ADMIN_PASSWORD to 12-72 bytes for initial setup")
	}
	_, err = s.pool.Exec(ctx, "insert into admin_accounts(username,password_hash,role,must_change) values('admin',$1,'platform',false) on conflict do nothing", hash)
	return err
}

func (s *server) current(r *http.Request, allowChange bool) administrator {
	c, err := r.Cookie("pd_session")
	must(err == nil && len(c.Value) == 43, 401, "请登录")
	var a administrator
	err = s.pool.QueryRow(r.Context(), `select a.username,a.role,coalesce(a.app,''),a.must_change
 from admin_sessions x join admin_accounts a using(username)
 where x.token_hash=$1 and x.expires_at>now() and not a.disabled`, digest(c.Value)).Scan(&a.Username, &a.Role, &a.App, &a.MustChange)
	must(err != pgx.ErrNoRows, 401, "会话已失效，请重新登录")
	check(err)
	must(allowChange || !a.MustChange, 403, "请先修改临时密码")
	return a
}

func cookie(w http.ResponseWriter, r *http.Request, key string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "pd_session", Value: key, Path: "/admin/", HttpOnly: true, MaxAge: age, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || os.Getenv("POINTS_SECURE_COOKIE") == "1"})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var v struct{ Username, Password string }
	decode(w, r, &v)
	s.mu.Lock()
	now := time.Now()
	if now.Sub(s.window) > time.Minute {
		s.attempts = 0
		s.window = now
	}
	s.attempts++
	limited := s.attempts > 30
	s.mu.Unlock()
	must(!limited, 429, "请稍后再试")
	must(len(v.Password) <= 72, 401, "账号或密码错误")
	ctx := r.Context()
	var a administrator
	var hash string
	err := s.pool.QueryRow(ctx, `select username,password_hash,role,coalesce(app,''),must_change
 from admin_accounts where username=$1 and not disabled`, v.Username).Scan(&a.Username, &hash, &a.Role, &a.App, &a.MustChange)
	if err != nil && err != pgx.ErrNoRows {
		check(err)
	}
	if err == pgx.ErrNoRows {
		hash = "$2a$10$7EqJtq98hPqEX7fNZaFWoO5c2r8Kxczx6YcBh2sJxc8L2kXj5h4QW"
	}
	ok := bcrypt.CompareHashAndPassword([]byte(hash), []byte(v.Password)) == nil
	must(ok && err == nil, 401, "账号或密码错误")
	key := token()
	tx, err := s.pool.Begin(ctx)
	check(err)
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(ctx, "delete from admin_sessions where expires_at<=now()")
	check(err)
	result, err := tx.Exec(ctx, `insert into admin_sessions(token_hash,username,expires_at)
 select $1,username,now()+interval '8 hours' from admin_accounts
 where username=$2 and password_hash=$3 and not disabled and role=$4 and coalesce(app,'')=$5 for update`, digest(key), a.Username, hash, a.Role, a.App)
	check(err)
	must(result.RowsAffected() == 1, 401, "账号已变更，请重新登录")
	check(tx.Commit(ctx))
	cookie(w, r, key, 28800)
	send(w, 200, a)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("pd_session"); err == nil {
		_, err = s.pool.Exec(r.Context(), "delete from admin_sessions where token_hash=$1", digest(c.Value))
		check(err)
	}
	cookie(w, r, "", -1)
	send(w, 200, M{"ok": true})
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	a := s.current(r, true)
	var v struct{ Current, Password string }
	decode(w, r, &v)
	must(v.Current != v.Password && len(v.Current) <= 72, 400, "请检查原密码，新密码不能与原密码相同")
	ctx := r.Context()
	var old string
	check(s.pool.QueryRow(ctx, "select password_hash from admin_accounts where username=$1", a.Username).Scan(&old))
	must(bcrypt.CompareHashAndPassword([]byte(old), []byte(v.Current)) == nil, 400, "原密码错误")
	hash, err := passwordHash(v.Password)
	if err != nil {
		panic(fault{400, err.Error()})
	}
	tx, err := s.pool.Begin(ctx)
	check(err)
	defer tx.Rollback(context.Background())
	result, err := tx.Exec(ctx, "update admin_accounts set password_hash=$1,must_change=false where username=$2 and password_hash=$3 and not disabled", hash, a.Username, old)
	check(err)
	must(result.RowsAffected() == 1, 409, "账号已变更，请重新登录")
	_, err = tx.Exec(ctx, "delete from admin_sessions where username=$1", a.Username)
	check(err)
	_, err = tx.Exec(ctx, "insert into admin_audit(actor,action,target,role,app,disabled) select username,'password.change',username,role,app,disabled from admin_accounts where username=$1", a.Username)
	check(err)
	check(tx.Commit(ctx))
	cookie(w, r, "", -1)
	send(w, 200, M{"ok": true})
}
