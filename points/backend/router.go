package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strings"

	"pointdesk"

	"github.com/jackc/pgx/v5"
)

func encode(v any) []byte { b, e := json.Marshal(v); check(e); return b }
func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(encode(v))
}
func decode(w http.ResponseWriter, r *http.Request, v any) {
	must(strings.Split(r.Header.Get("Content-Type"), ";")[0] == "application/json", 415, "请使用 application/json")
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	must(d.Decode(v) == nil && d.Decode(new(any)) == io.EOF, 400, "请求字段或格式错误")
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	ui, _ := fs.Sub(pointdesk.Assets, "frontend")
	mux.Handle("/", http.FileServerFS(ui))
	mux.HandleFunc("GET /docs/{file}", func(w http.ResponseWriter, r *http.Request) {
		f := r.PathValue("file")
		must(f == "api.md" || f == "openapi.json", 404, "文档不存在")
		b, e := pointdesk.Assets.ReadFile("docs/" + f)
		check(e)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if f == "openapi.json" {
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = w.Write(b)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		check(s.pool.Ping(r.Context()))
		send(w, 200, M{"service": "PointDesk"})
	})
	s.adminRoutes(mux)
	mux.HandleFunc("/admin/apps", func(w http.ResponseWriter, r *http.Request) {
		a := s.current(r, false)
		if r.Method == "GET" {
			send(w, 200, rows(r.Context(), s.pool, "select id,name from applications where $1='' or id=$1 order by created_at,id", a.App))
			return
		}
		must(r.Method == "POST", 405, "不支持该方法")
		a.platform()
		var v struct{ ID, Name string }
		decode(w, r, &v)
		_, e := s.pool.Exec(r.Context(), "insert into applications(id,name) values($1,$2)", id(v.ID), name(v.Name))
		check(e)
		send(w, 201, M{"id": v.ID})
	})
	mux.HandleFunc("/admin/apps/{app}/{action}", s.api)
	mux.HandleFunc("/api/v1/{action}", s.api)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		defer func() {
			if p := recover(); p != nil {
				if f, ok := p.(fault); ok {
					send(w, f.status, M{"error": f.msg})
					return
				}
				log.Printf("%s %s: %v", r.Method, r.URL.Path, p)
				send(w, 500, M{"error": "处理失败，请使用原幂等键重试"})
			}
		}()
		if o := r.Header.Get("Origin"); o != "" && r.Method != "GET" {
			u, e := url.Parse(o)
			must(e == nil && strings.EqualFold(u.Host, r.Host) && (u.Scheme == "http" || u.Scheme == "https"), 403, "来源不匹配")
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *server) api(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	app, action := r.PathValue("app"), r.PathValue("action")
	actor, scope := "admin", "admin"
	if app != "" {
		a := s.current(r, false)
		id(app)
		must(a.Role == "platform" || a.App == app, 403, "无权访问此应用")
		actor = "admin:" + a.Username
	} else {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		must(ok && len(key) >= 32, 401, "缺少业务密钥")
		e := s.pool.QueryRow(ctx, "select app,id,scope from api_keys where digest=$1 and not revoked", digest(key)).Scan(&app, &actor, &scope)
		must(e != pgx.ErrNoRows, 401, "密钥无效")
		check(e)
		actor = "key:" + actor
	}
	if r.Method == "GET" {
		send(w, 200, s.read(ctx, app, scope, action, r.URL.Query()))
		return
	}
	must(r.Method == "POST", 405, "不支持该方法")
	var v command
	decode(w, r, &v)
	must(len(v.Note) <= 512, 400, "备注过长")
	out, replay := s.write(ctx, app, actor, scope, action, r.Header.Get("Idempotency-Key"), v)
	if replay {
		w.Header().Set("Idempotent-Replay", "true")
	}
	send(w, 200, out)
}
