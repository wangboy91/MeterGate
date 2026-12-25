package main

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"testing"
)

func TestAdminIsolation(t *testing.T) {
	f := setup(t)
	f.create("b")
	const path = "/admin/administrators"
	account := M{"username": "operator", "role": "application", "app": "a", "password": "temporary-password"}
	f.call("", path, "", account, 200)
	f.call("", path, "", account, 409)
	f.call("", path, "", M{"username": "invalid", "role": "application", "app": "absent", "password": "temporary-password"}, 400)
	f.call("", path+"/admin", "", M{"username": "admin", "role": "platform", "disabled": true}, 403)
	f.call(f.key, path, "", nil, 401)
	f.call("", path, "", nil, 200)
	jar, _ := cookiejar.New(nil)
	op := *f
	op.admin = &http.Client{Jar: jar}
	login := func(pass string, code int) M {
		return op.call("", "/admin/login", "", M{"username": "operator", "password": pass}, code).(M)
	}
	assert(t, login("temporary-password", 200)["must_change"], true)
	op.call("", "/admin/apps", "", nil, 403)
	op.call("", "/admin/apps/a/accounts", "", nil, 403)
	op.call("", "/admin/password", "", M{"current": "wrong", "password": "updated-password"}, 400)
	op.call("", "/admin/password", "", M{"current": "temporary-password", "password": "updated-password"}, 200)
	op.call("", "/admin/me", "", nil, 401)
	login("temporary-password", 401)
	assert(t, login("updated-password", 200)["must_change"], false)
	list := op.call("", "/admin/apps", "", nil, 200).([]any)
	assert(t, len(list), 1)
	assert(t, list[0].(M)["id"], "a")
	op.call("", path, "", nil, 403)
	op.call("", path, "", M{"username": "hacker", "role": "platform", "password": "another-password"}, 403)
	op.call("", path+"/operator", "", M{"username": "operator", "role": "platform"}, 403)
	op.call("", "/admin/apps", "", M{"id": "c", "name": "test"}, 403)
	for _, action := range []string{"accounts", "summary", "keys", "orders", "movements", "lots", "plans", "currencies"} {
		op.call("", "/admin/apps/a/"+action, "", nil, 200)
		op.call("", "/admin/apps/b/"+action, "", nil, 403)
	}
	op.call("", "/admin/apps/b/grant", "leak", grant("ref", "gift", 7), 403)
	op.call("", "/admin/apps/b/keys", "", M{"id": "bad", "name": "bad", "scope": "all"}, 403)
	op.call("", "/admin/apps/a/grant", "ok", grant("ref", "gift", 7), 200)
	entry := f.call("", "/admin/apps/a/movements", "", nil, 200).([]any)[0].(M)
	assert(t, entry["actor"], "admin:operator")
	delete(account, "password")
	account["app"] = "b"
	f.call("", path+"/operator", "", account, 200)
	op.call("", "/admin/apps/a/accounts", "", nil, 401)
	assert(t, login("updated-password", 200)["app"], "b")
	op.call("", "/admin/apps/a/accounts", "", nil, 403)
	account["disabled"] = true
	f.call("", path+"/operator", "", account, 200)
	op.call("", "/admin/me", "", nil, 401)
	login("updated-password", 401)
	account["disabled"] = false
	account["password"] = "new-temporary-password"
	f.call("", path+"/operator", "", account, 200)
	login("updated-password", 401)
	assert(t, login("new-temporary-password", 200)["must_change"], true)
	if err := f.s.bootstrap(context.Background(), "different-password"); err != nil {
		t.Fatal(err)
	}
	f.call("", "/admin/login", "", M{"username": "admin", "password": "demo-login-for-test"}, 200)
}
