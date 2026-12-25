package main

import (
	"context"
	"net/http"
)

func (s *server) adminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/login", s.login)
	mux.HandleFunc("POST /admin/logout", s.logout)
	mux.HandleFunc("POST /admin/password", s.changePassword)
	mux.HandleFunc("GET /admin/me", func(w http.ResponseWriter, r *http.Request) { send(w, 200, s.current(r, true)) })
	mux.HandleFunc("GET /admin/administrators", func(w http.ResponseWriter, r *http.Request) {
		s.current(r, false).platform()
		send(w, 200, rows(r.Context(), s.pool, `select username,role,coalesce(app,'') app,disabled,must_change
   from admin_accounts order by role desc,username`))
	})
	mux.HandleFunc("POST /admin/administrators", s.saveAdministrator)
	mux.HandleFunc("POST /admin/administrators/{username}", s.saveAdministrator)
}

func (s *server) saveAdministrator(w http.ResponseWriter, r *http.Request) {
	actor := s.current(r, false)
	actor.platform()
	var v struct {
		Username, Role, App, Password string
		Disabled                      bool
	}
	decode(w, r, &v)
	id(v.Username)
	create := r.PathValue("username") == ""
	must(create || r.PathValue("username") == v.Username, 400, "账号不可更名")
	must(v.Username != actor.Username, 403, "不能编辑本人账号，请使用修改密码")
	must(v.Role == "platform" || v.Role == "application", 400, "角色无效")
	if v.Role == "application" {
		id(v.App)
	} else {
		must(v.App == "", 400, "平台账号不可绑定应用")
	}
	var hash string
	var err error
	if create || v.Password != "" {
		hash, err = passwordHash(v.Password)
		if err != nil {
			panic(fault{400, err.Error()})
		}
	}
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	check(err)
	defer tx.Rollback(context.Background())
	u := unit{ctx: ctx, tx: tx}
	// Serialize platform account edits. Recheck the operator to prevent two
	// platform accounts from disabling or demoting each other concurrently.
	u.exec("lock table admin_accounts in share row exclusive mode")
	c, err := r.Cookie("pd_session")
	check(err)
	must(u.number(`select count(*) from admin_accounts a join admin_sessions s using(username)
 where a.username=$1 and a.role='platform' and not a.disabled and not a.must_change
 and s.token_hash=$2 and s.expires_at>now()`, actor.Username, digest(c.Value)) == 1, 403, "需要平台管理员权限")
	if v.Role == "application" {
		must(u.number("select count(*) from applications where id=$1", v.App) == 1, 400, "请选择有效应用")
	}
	action := "administrator.create"
	if create {
		u.exec("insert into admin_accounts(username,role,app,disabled,password_hash) values($1,$2,nullif($3,''),$4,$5)", v.Username, v.Role, v.App, v.Disabled, hash)
	} else {
		action = "administrator.update"
		if hash != "" {
			action = "administrator.reset"
		}
		result, err := tx.Exec(ctx, `update admin_accounts set role=$2,app=nullif($3,''),disabled=$4,
  password_hash=coalesce(nullif($5,''),password_hash),must_change=must_change or $5<>''
  where username=$1`, v.Username, v.Role, v.App, v.Disabled, hash)
		check(err)
		must(result.RowsAffected() == 1, 404, "账号不存在")
		u.exec("delete from admin_sessions where username=$1", v.Username)
	}
	u.exec(`insert into admin_audit(actor,action,target,role,app,disabled) values($1,$2,$3,$4,nullif($5,''),$6)`, actor.Username, action, v.Username, v.Role, v.App, v.Disabled)
	check(tx.Commit(ctx))
	send(w, 200, M{"username": v.Username})
}
