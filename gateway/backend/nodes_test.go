package main

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTextNode(t *testing.T) {
	t.Setenv("MOCK_SECRET", "fixture")
	var calls atomic.Int32
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer mock.Close()
	providers := map[string]Provider{}
	for _, id := range []string{"a", "b"} {
		providers[id] = Provider{Supplier: "mock", Model: id, Kind: "chat", Lane: "paid", Cap: 1000, Path: "/chat", Input: 500, Output: 1000}
	}
	x := newAccessFixture(t, providers, map[string]Supplier{"mock": {Name: "mock", BaseURL: mock.URL, KeyEnv: "MOCK_SECRET"}}, mock.Client())
	ctx := context.Background()
	pool, e := pgxpool.NewWithConfig(ctx, x.s.pool.Config())
	check(e)
	defer pool.Close()
	worker := &Server{pool: pool, textNode: "text-1", client: mock.Client()}
	guard, e := pool.Acquire(ctx)
	check(e)
	defer guard.Release()
	second, e := x.s.pool.Acquire(ctx)
	check(e)
	defer second.Release()
	if !claimNode(ctx, guard, worker.textNode) || claimNode(ctx, second, worker.textNode) {
		t.Fatal("duplicate node allowed")
	}
	h := httptest.NewServer(worker.router())
	defer h.Close()
	y := &accessFixture{t: t, s: worker, url: h.URL, client: h.Client()}
	for _, path := range []string{"/admin/configuration", "/v1/tasks/abc", "/console/"} {
		res, e := h.Client().Get(h.URL + path)
		check(e)
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatal(path, res.StatusCode)
		}
	}
	policy, key, id := x.issue("agent")
	const path = "/v1/chat/completions"
	body := map[string]any{"model": "public", "max_tokens": 20, "messages": []any{map[string]string{"role": "user", "content": "hello"}}}
	y.do("POST", path, key, "same", "", body, 200)
	if x.do("POST", path, key, "same", "", body, 200)["replay"] != true || calls.Load() != 1 {
		t.Fatal("duplicate upstream request")
	}
	x.do("POST", path, key, "primary", "", body, 200)
	policy.Disabled = true
	x.save("PUT", "keys/"+id, policy)
	y.do("POST", path, key, "revoked", "", body, 403)
	_, e = pool.Exec(ctx, "update requests set state='running'")
	check(e)
	x.s.recoverOwned(ctx)
	verify := func(id, want string) {
		t.Helper()
		var state string
		check(pool.QueryRow(ctx, "select state from requests where id=$1", id).Scan(&state))
		if state != want {
			t.Fatalf("%s: %s != %s", id, state, want)
		}
	}
	verify("primary", "review")
	verify("same", "running")
	worker.recoverOwned(ctx)
	verify("same", "review")
}
