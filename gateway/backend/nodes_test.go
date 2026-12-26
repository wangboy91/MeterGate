package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTextNode(t *testing.T) {
	t.Setenv("MOCK_SECRET", "fixture")
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 4 {
			close(entered)
			select {
			case <-release:
			case <-time.After(8 * time.Second):
			}
		}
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
	// Cross-node recovery uses the application credential, never admin access.
	k := keyInput{Name: "shop", Features: []string{"explain"}, Aliases: []string{"public"}}
	app := str(x.save("POST", "keys", k)["token"])
	hdr := []string{"X-External-User-Id", "U1", "X-Feature-Code", "explain"}
	post := map[string]string{"model": "public"}
	x.do("GET", "/v1/requests/late", app, "", "", nil, 404, hdr...)
	for range 2 {
		if y.do("POST", "/v1/requests/late/close", app, "late", "", post, 200, hdr...)["state"] != "cancelled" {
			t.Fatal("missing tombstone")
		}
	}
	x.do("POST", path, app, "late", "", body, 409, hdr...)
	y.do("GET", "/v1/requests/late", app, "", "", nil, 404, "X-External-User-Id", "U2", "X-Feature-Code", "explain")
	x.do("POST", path, app, "completed", "", body, 200, hdr...)
	if y.do("POST", "/v1/requests/completed/close", app, "completed", "", post, 200, hdr...)["state"] != "succeeded" || calls.Load() != 3 {
		t.Fatal("late call or clobbered success")
	}
	// A close concurrent with an admitted request cannot authorize a refund.
	req, err := http.NewRequest("POST", x.url+path, bytes.NewReader(encoded(body)))
	check(err)
	req.Header.Set("Authorization", "Bearer "+app)
	req.Header.Set("Idempotency-Key", "live")
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	done := make(chan int, 1)
	go func() {
		resp, err := x.client.Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	select {
	case <-entered:
	case status := <-done:
		t.Fatalf("early completion: %d", status)
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never started")
	}
	if y.do("POST", "/v1/requests/live/close", app, "live", "", post, 200, hdr...)["state"] != "running" {
		t.Fatal("closed a live request")
	}
	// Hold the application budget lock on another node during completion.
	tx, err := pool.Begin(ctx)
	check(err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended('test',0))")
	check(err)
	close(release)
	select {
	case status := <-done:
		if status != 200 {
			t.Fatalf("completion: %d", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("completion blocked on budget lock")
	}
	check(tx.Rollback(ctx))
	if y.do("GET", "/v1/requests/live", app, "", "", nil, 200, hdr...)["state"] != "succeeded" || calls.Load() != 4 {
		t.Fatal("lost live completion")
	}
	other := str(x.save("POST", "keys", k)["token"])
	x.do("GET", "/v1/requests/completed", other, "", "", nil, 404, hdr...)
	_, e = pool.Exec(ctx, "update requests set state='running',created=now()-interval '12 minutes' where id='completed'")
	check(e)
	check(worker.reviewStale(ctx))
	if got := x.do("GET", "/v1/requests/completed", app, "", "", nil, 200, hdr...); got["state"] != "running" {
		t.Fatal("wrong node swept")
	}
	check(x.s.reviewStale(ctx))
	if got := x.do("GET", "/v1/requests/completed", app, "", "", nil, 200, hdr...); got["state"] != "review" {
		t.Fatal("orphan not flagged")
	}
	policy.Disabled = true
	x.save("PUT", "keys/"+id, policy)
	y.do("POST", path, key, "revoked", "", body, 403)
	_, e = pool.Exec(ctx, "update requests set state='running' where id in ('primary','same')")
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
