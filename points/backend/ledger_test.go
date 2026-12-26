package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixture struct {
	t     *testing.T
	s     *server
	url   string
	admin *http.Client
	key   string
}

func setup(t *testing.T) *fixture {
	dsn := os.Getenv("POINTS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set POINTS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	root, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("pd_test_%d", time.Now().UnixNano())
	if _, err = root.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Exec(ctx, "drop schema "+schema+" cascade"); err != nil {
			t.Error(err)
		}
		root.Close(ctx)
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = ensureSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	srv := &server{pool: pool}
	if err := srv.bootstrap(ctx, "demo-login-for-test"); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(srv.handler())
	t.Cleanup(h.Close)
	jar, _ := cookiejar.New(nil)
	f := &fixture{t, srv, h.URL, &http.Client{Jar: jar}, ""}
	f.call("", "/admin/login", "", M{"username": "admin", "password": "demo-login-for-test"}, 200)
	f.key = f.create("a")
	return f
}
func (f *fixture) call(key, path, nonce string, v M, want int) any {
	f.t.Helper()
	method := "GET"
	if v != nil {
		method = "POST"
	}
	req, err := http.NewRequest(method, f.url+path, bytes.NewReader(encode(v)))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", nonce)
	client := f.admin
	if key != "" {
		client = http.DefaultClient
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := client.Do(req)
	if err != nil {
		f.t.Error(err)
		return nil
	}
	defer res.Body.Close()
	var data any
	if err = json.NewDecoder(res.Body).Decode(&data); err != nil || res.StatusCode != want {
		f.t.Errorf("%s: wanted %d got %d %v %v", path, want, res.StatusCode, data, err)
	}
	return data
}
func (f *fixture) create(app string) string {
	f.call("", "/admin/apps", "", M{"id": app, "name": app}, 201)
	root := "/admin/apps/" + app + "/"
	f.call("", root+"currencies", "", M{"id": "pts", "name": "积分", "priority": "gift,membership,purchase", "credit_limit": 20}, 200)
	return f.call("", root+"keys", "", M{"id": "ops", "name": "test", "scope": "all"}, 200).(M)["token"].(string)
}
func (f *fixture) write(k string, v M) M {
	f.t.Helper()
	return f.call(f.key, "/api/v1/"+k, token(), v, 200).(M)
}
func (f *fixture) read(k string) any { return f.call(f.key, "/api/v1/"+k, "", nil, 200) }
func grant(ref, source string, n int) M {
	return M{"id": ref, "member": "U1", "currency": "pts", "amount": n, "source": source}
}
func assert(t *testing.T, v any, want any) {
	t.Helper()
	if fmt.Sprint(v) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", v, want)
	}
}
func TestLedgerAndScopes(t *testing.T) {
	f := setup(t)
	for _, q := range []string{"summary", "trend?currency=pts", "accounts", "lots", "orders", "movements", "keys", "plans", "currencies"} {
		f.call("", "/admin/apps/a/"+q, "", nil, 200)
	}
	v := grant("payment", "purchase", 70)
	for range 2 {
		assert(t, f.call(f.key, "/api/v1/grant", "abc", v, 200).(M)["account"].(M)["available"], 70)
	}
	f.call(f.key, "/api/v1/grant", "abc", grant("payment", "purchase", 71), 409)
	f.call(f.key, "/api/v1/grant", "", v, 400)
	f.write("grant", grant("bonus", "gift", 30))
	open := f.write("open", M{"member": "U1", "currency": "pts", "id": "o", "amount": 60})
	assert(t, open["account"].(M)["available"], 40)
	assert(t, open["account"].(M)["frozen"], 60)
	r := f.write("settle", M{"order_id": "o", "amount": 43})
	assert(t, r["account"].(M)["available"], 57)
	detail := f.read("order?id=o").(M)
	splits := detail["allocations"].([]any)
	assert(t, splits[0].(M)["source"], "gift")
	assert(t, splits[1].(M)["amount"], 13)
	assert(t, f.write("refund", M{"order_id": "o", "amount": 10})["state"], "partial")
	assert(t, f.write("refund", M{"order_id": "o"})["account"].(M)["available"], 100)
	f.call(f.key, "/api/v1/refund", "new", M{"order_id": "o"}, 409)
	restored := f.read("order?id=o").(M)["allocations"].([]any)[0].(M)
	assert(t, restored["original"], 30)
	assert(t, restored["amount"], 0)
	assert(t, len(f.read("movements?member=U1").([]any)), 6)
	assert(t, f.read("accounts?member=U1").([]any)[0].(M)["available"], 100)
	f.call(f.key, "/api/v1/accounts", "", nil, 400)
	f.call(f.key, "/api/v1/keys", "", nil, 403)
	read := f.call("", "/admin/apps/a/keys", "", M{"id": "query", "name": "readonly", "scope": "read"}, 200).(M)["token"].(string)
	f.call(read, "/api/v1/grant", "xx", v, 403)
	f.call("", "/admin/apps/a/revoke", "", M{"id": "query"}, 200)
	f.call(read, "/api/v1/accounts?member=U1", "", nil, 401)
	other := f.create("b")
	f.call(other, "/api/v1/order?id=o", "", nil, 404)
	f.call(other, "/api/v1/grant", "abc", grant("payment", "purchase", 12), 200)
	assert(t, f.call(other, "/api/v1/accounts?member=U1", "", nil, 200).([]any)[0].(M)["available"], 12)
	assert(t, f.read("accounts?member=U1").([]any)[0].(M)["available"], 100)
}
func TestVersionAndBudget(t *testing.T) {
	f := setup(t)
	p := M{"name": "试算", "currency": "pts", "id": "gen", "mode": "pre", "rates": M{"input": 2, "image": 4000}, "required": []string{"input"}}
	f.call("", "/admin/apps/a/plans", "", p, 200)
	assert(t, f.read("quote?plan=gen&quantities=%7B%22input%22:500%7D").(M)["amount"], 1)
	f.write("grant", grant("bonus", "gift", 100))
	order := M{"member": "U1", "id": "job", "amount": 2, "plan": "gen", "version": 1}
	f.write("open", order)
	p["rates"] = M{"image": 8000}
	delete(p, "required")
	f.call("", "/admin/apps/a/plans", "", p, 200)
	order["id"] = "new"
	f.call(f.key, "/api/v1/open", "new", order, 409)
	item := M{"id": "item", "order_id": "job", "metric": "image", "quantity": 2}
	f.call(f.key, "/api/v1/item", "x", item, 409)
	f.write("increase", M{"order_id": "job", "amount": 8})
	f.write("item", item)
	f.call(f.key, "/api/v1/settle", "missing", M{"order_id": "job"}, 409)
	for i := range 2 {
		f.write("item", M{"id": fmt.Sprint(i), "order_id": "job", "metric": "input", "quantity": 250})
	}
	assert(t, f.write("settle", M{"order_id": "job"})["due"], 9)
	assert(t, f.read("order?id=job").(M)["version"], 1)
	assert(t, f.call("", "/admin/apps/a/summary", "", nil, 200).([]any)[0].(M)["spent"], 9)
}
func TestCreditPendingAndExpiry(t *testing.T) {
	f := setup(t)
	a := f.write("charge", M{"member": "U1", "currency": "pts", "id": "post", "amount": 18, "mode": "post"})["account"].(M)
	assert(t, a["debt"], 18)
	assert(t, a["capacity"], 2)
	f.call(f.key, "/api/v1/charge", "x", M{"member": "U1", "currency": "pts", "id": "over", "amount": 3, "mode": "post"}, 409)
	assert(t, f.write("grant", grant("pay", "purchase", 50))["account"].(M)["available"], 32)
	f.write("open", M{"member": "U1", "currency": "pts", "id": "pre", "amount": 25})
	assert(t, f.write("settle", M{"order_id": "pre", "amount": 45})["state"], "pending")
	f.write("refund", M{"order_id": "post"})
	assert(t, f.write("settle", M{"order_id": "pre"})["account"].(M)["available"], 5)
	f.write("grant", grant("g", "gift", 100))
	f.write("open", M{"member": "U1", "currency": "pts", "id": "cancel", "amount": 90})
	if _, err := f.s.pool.Exec(context.Background(), "update lots set expires_at=now()-interval '1 minute' where id='g'"); err != nil {
		t.Fatal(err)
	}
	assert(t, f.write("cancel", M{"order_id": "cancel"})["account"].(M)["available"], 5)
	f.write("grant", grant("bad", "gift", 5))
	assert(t, f.write("reverse", M{"id": "bad"})["account"].(M)["available"], 5)
}
func TestConcurrentSpending(t *testing.T) {
	f := setup(t)
	f.write("grant", grant("ref", "purchase", 30))
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			ref := fmt.Sprintf("order-%d", i%3)
			f.call(f.key, "/api/v1/charge", ref, M{"member": "U1", "currency": "pts", "id": ref, "amount": 10}, 200)
		})
	}
	wg.Wait()
	assert(t, len(f.read("orders?member=U1").([]any)), 3)
	assert(t, f.read("accounts?member=U1").([]any)[0].(M)["available"], 0)
	f.call(f.key, "/api/v1/charge", "over", M{"member": "U1", "currency": "pts", "id": "over", "amount": 1}, 409)
}

func TestReplicaLedger(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pool, err := pgxpool.NewWithConfig(ctx, f.s.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	srv := &server{pool: pool}
	h := httptest.NewServer(srv.handler())
	defer h.Close()
	other := &fixture{t, srv, h.URL, f.admin, f.key}
	// An unrelated member can commit while the first member is blocked.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	u := unit{ctx: ctx, tx: tx, app: "a"}
	u.exec("select id from applications where id='a' for share")
	u.lock(2, "U1")
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	f.s.write(deadline, "a", "test", "fund", "grant", "u2", command{ID: "gift2", Member: "U2", Currency: "pts", Amount: 12, Source: "gift"})
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			target := []*fixture{f, other}[i%2]
			target.call(f.key, "/api/v1/grant", "same", grant("g", "gift", 30), 200)
		})
	}
	wg.Wait()
	other.call(f.key, "/api/v1/grant", "same", M{"id": "g2", "member": "U2", "amount": 30, "source": "gift", "currency": "pts"}, 409)
	f.write("open", M{"id": "ord", "member": "U1", "currency": "pts", "amount": 30})
	other.call(f.key, "/api/v1/settle", "bad", M{"order_id": "ord", "member": "U2", "amount": 10}, 409)
	for i := range 12 {
		wg.Go(func() {
			target := []*fixture{f, other}[i%2]
			target.call(f.key, "/api/v1/cancel", "cancel-1", M{"order_id": "ord"}, 200)
		})
	}
	wg.Wait()
	assert(t, len(other.read("movements?member=U1").([]any)), 3)
	assert(t, f.read("accounts?member=U1").([]any)[0].(M)["available"], 30)
	assert(t, f.read("accounts?member=U2").([]any)[0].(M)["available"], 12)
}

func TestBatchSettlement(t *testing.T) {
	f := setup(t)
	f.call("", "/admin/apps/a/plans", "", M{"name": "copy", "id": "copy", "currency": "pts", "mode": "pre", "rates": M{"input": 10, "output": 40}, "required": []string{"input", "output"}}, 200)
	f.write("grant", grant("pay", "purchase", 100))
	f.write("open", M{"id": "o", "member": "U1", "amount": 60, "plan": "copy", "version": 1})
	a := M{"id": "a", "metric": "input", "quantity": 1500}
	b := M{"id": "b", "metric": "output", "quantity": 700}
	for _, items := range [][]M{{a}, {a, a}, {a, {"id": "z", "metric": "output", "quantity": 9000}}} {
		f.call(f.key, "/api/v1/settle", "settle", M{"order_id": "o", "items": items}, 409)
		o := f.read("order?id=o").(M)
		assert(t, o["state"], "open")
		assert(t, len(o["items"].([]any)), 0)
	}
	payload := M{"order_id": "o", "items": []M{a, b}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { f.call(f.key, "/api/v1/settle", "settle", payload, 200) })
	}
	wg.Wait()
	o := f.read("order?id=o").(M)
	assert(t, o["state"], "settled")
	assert(t, o["due"], 43)
	assert(t, len(o["items"].([]any)), 2)
	history := f.read("movements?member=U1").([]any)
	assert(t, len(history), 3)
	for i, action := range []string{"settle", "open", "grant"} {
		assert(t, history[i].(M)["action"], action)
	}
	assert(t, f.read("accounts?member=U1").([]any)[0].(M)["available"], 57)
	f.call(f.key, "/api/v1/settle", "settle", M{"order_id": "o"}, 409)
}
