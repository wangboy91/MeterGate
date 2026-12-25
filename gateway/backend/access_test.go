package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type accessFixture struct {
	t      *testing.T
	s      *Server
	url    string
	cookie *http.Cookie
	client *http.Client
}

func newAccessFixture(t *testing.T, providers map[string]Provider, suppliers map[string]Supplier, transport *http.Client) *accessFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(dsn)
	check(e)
	schema := fmt.Sprintf("access_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	exec := func(sql string) { _, err := pool.Exec(ctx, sql); check(err) }
	exec("create schema " + schema)
	t.Cleanup(func() { defer pool.Close(); exec("drop schema " + schema + " cascade") })
	for _, file := range []string{"001", "002-text-nodes"} {
		ddl, err := os.ReadFile("../db/" + file + ".sql")
		check(err)
		exec(string(ddl))
	}
	t.Setenv("MG_ADMIN_USER", "tester")
	t.Setenv("MG_ADMIN_PASSWORD", "temporary-test")
	f := Feature{Name: "Chat", Lane: "paid", Daily: 1000000, Limit: 3, Routes: map[string][]string{"public": {"a", "b"}}, Affinity: map[string]int{"public": 10}}
	app := App{Name: "test", Daily: 1000000, UserDaily: 1000000, Limit: 3, UserLimit: 3, Features: map[string]Feature{"explain": f}}
	s := &Server{pool: pool, client: transport, Config: Config{Apps: map[string]App{"test": app}, Suppliers: suppliers, Providers: providers}}
	server := httptest.NewServer(s.router())
	t.Cleanup(server.Close)
	x := &accessFixture{t: t, s: s, url: server.URL, client: server.Client()}
	x.do("POST", "/admin/login", "", "", "", map[string]string{"Username": "tester", "Password": "temporary-test"}, 200)
	x.do("POST", "/admin/password", "", "", "", map[string]string{"Current": "temporary-test", "Password": "replacement-test"}, 200)
	return x
}
func (x *accessFixture) do(method, path, key, id, session string, body any, want int, extra ...string) map[string]any {
	x.t.Helper()
	req, e := http.NewRequest(method, x.url+path, bytes.NewReader(encoded(body)))
	check(e)
	if strings.HasPrefix(path, "/admin/") && x.cookie != nil {
		req.AddCookie(x.cookie)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if id != "" {
		req.Header.Set("Idempotency-Key", id)
	}
	if session != "" {
		req.Header.Set("X-Session-ID", session)
	}
	for i := 0; i < len(extra); i += 2 {
		req.Header.Set(extra[i], extra[i+1])
	}
	resp, e := x.client.Do(req)
	check(e)
	defer resp.Body.Close()
	for _, cookie := range resp.Cookies() {
		if cookie.Name == "mg_admin" {
			x.cookie = cookie
		}
	}
	b, e := io.ReadAll(resp.Body)
	check(e)
	if resp.StatusCode != want {
		var status int
		_ = x.s.pool.QueryRow(context.Background(), "select status from attempts where id=$1 order by n desc limit 1", id).Scan(&status)
		x.t.Fatalf("%s HTTP %d (want %d) error=%v upstream=%d", path, resp.StatusCode, want, parseEvent(b)["error"], status)
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return map[string]any{"sse": string(b), "id": resp.Header.Get("X-Request-ID")}
	}
	var v any
	check(json.Unmarshal(b, &v))
	if m := obj(v); m != nil {
		return m
	}
	return map[string]any{"items": v}
}
func (x *accessFixture) save(method, path string, v any) map[string]any {
	return x.do(method, "/admin/apps/test/"+path, "", "", "", map[string]any{"Revision": x.s.state.Load().revision, "Value": v}, 200)
}
func (x *accessFixture) issue(mode string) (keyInput, string, string) {
	k := keyInput{Name: mode, Features: []string{"explain"}, Aliases: []string{"public"}, Policy: Policy{Mode: mode, Lanes: []string{"paid"}, Expires: time.Now().Unix() + 600, LogMode: "stats", LogDays: 1, Concurrency: 1, DailyTokens: 25000, MonthlyCost: 1000000}}
	if mode == "agent" {
		k.Owner = "U1"
	}
	out := x.save("POST", "keys", k)
	return k, str(out["token"]), str(out["id"])
}
func (x *accessFixture) exchange(key string) string {
	return str(x.do("POST", "/v1/token", key, "", "", map[string]string{"user_id": "U1", "feature": "explain"}, 200)["access_token"])
}

func (x *accessFixture) exercise() {
	t := x.t
	ag, agent, aid := x.issue("agent")
	biz, secret, bid := x.issue("business")
	token := x.exchange(secret)
	const path = "/v1/chat/completions"
	body := map[string]any{"model": "public", "max_tokens": 24, "stream": true, "messages": []any{map[string]string{"role": "user", "content": "Reply with OK."}}}
	x.do("POST", path, secret, "blocked", "", body, 403)
	x.do("POST", path, token+"x", "blocked", "", body, 403)
	x.do("POST", path, token, "blocked", "", body, 403, "X-External-User-Id", "U2")
	x.do("POST", path, agent, "blocked", "", body, 403, "X-Feature-Code", "another")
	x.do("GET", "/v1/models", agent, "", "", nil, 200)
	x.do("POST", "/v1/token", agent, "", "", body, 403)
	chat := func(tok, id, sess, want string, hit bool) string {
		t.Helper()
		out := x.do("POST", path, tok, id, sess, body, 200)
		if !strings.Contains(str(out["sse"]), "[DONE]") || !strings.Contains(str(out["sse"]), `"model":"public"`) {
			t.Fatal("stream did not finish with public alias")
		}
		if id == "" {
			id = str(out["id"])
		}
		detail := x.do("GET", "/admin/apps/test/requests/"+id, "", "", "", nil, 200)
		request := obj(detail["request"])
		attempts := list(detail["attempts"])
		if len(attempts) != 1 {
			t.Fatal("expected one attempt")
		}
		attempt := obj(attempts[0])
		t.Logf("mode=%s route=%v pin=%v in=%v cached=%v out=%v state=%v", request["access_mode"], attempt["provider"], request["affinity"], attempt["input"], attempt["cached"], attempt["output"], request["state"])
		if request["state"] != "succeeded" || request["affinity"] != hit || attempt["provider"] != want || attempt["input"] == nil || attempt["output"] == nil || obj(detail["log"])["request"] != nil || obj(detail["log"])["response"] != nil {
			t.Fatal("route, metering or log mismatch")
		}
		return id
	}
	id := chat(agent, "", "test-session", "a", false)
	if x.do("POST", path, agent, id, "test-session", body, 200)["replay"] != true {
		t.Fatal("duplicate request")
	}
	order := routeInput{Alias: "public", Order: []string{"b", "a"}}
	x.save("PUT", "routes/explain", order)
	chat(agent, "second", "test-session", "a", true)
	chat(token, "business", "test-session", "b", false)
	if x.do("POST", path, x.exchange(secret), "business", "test-session", body, 200)["replay"] != true {
		t.Fatal("JWT rotation broke replay")
	}
	order.Clear = true
	x.save("PUT", "routes/explain", order)
	chat(agent, "cleared", "test-session", "b", false)
	for _, dim := range []string{"member", "key", "model", "feature", "session", "alias", "modality", "request"} {
		rows := list(x.do("GET", "/admin/apps/test/records/usage?by="+dim+"&period=month&q="+aid, "", "", "", nil, 200)["items"])
		if len(rows) == 0 || dim == "key" && (obj(rows[0])["pinned"] != float64(1) || obj(rows[0])["requests"] != float64(3)) {
			t.Fatalf("usage %s %v", dim, rows)
		}
	}
	logs := list(x.do("GET", "/admin/apps/test/records/logs?q="+bid, "", "", "", nil, 200)["items"])
	if len(logs) != 1 || obj(logs[0])["session"] == "test-session" {
		t.Fatal("log filtering")
	}
	ag.DailyTokens = 1
	x.save("PUT", "keys/"+aid, ag)
	x.do("POST", path, agent, "daily", "", body, 429)
	ag.DailyTokens = 25000
	ag.MonthlyCost = 1
	x.save("PUT", "keys/"+aid, ag)
	x.do("POST", path, agent, "monthly", "", body, 429)
	biz.Disabled = true
	x.save("PUT", "keys/"+bid, biz)
	x.do("POST", path, token, "disabled", "", body, 403)
}

func TestApplicationUserJWT(t *testing.T) {
	t.Setenv("MG_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("MOCK_SECRET", "fixture")
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`)
	}))
	defer mock.Close()
	providers := map[string]Provider{}
	for _, id := range []string{"a", "b"} {
		providers[id] = Provider{Supplier: "mock", Model: id, Kind: "chat", Lane: "paid", Cap: 1000, Path: "/chat", Input: 500, Output: 1000}
	}
	x := newAccessFixture(t, providers, map[string]Supplier{"mock": {Name: "mock", BaseURL: mock.URL, KeyEnv: "MOCK_SECRET"}}, mock.Client())
	const path = "/v1/chat/completions"
	body := map[string]any{"model": "public", "messages": []any{map[string]string{"role": "user", "content": "hello"}}}
	headers := []string{"X-External-User-Id", "U1", "X-Feature-Code", "explain"}
	input := map[string]string{"user_id": "U1", "feature": "explain"}
	k := keyInput{Name: "application", Features: []string{"explain"}, Aliases: []string{"public"}}
	out := x.save("POST", "keys", k)
	key, id := str(out["token"]), str(out["id"])
	x.do("POST", "/v1/token", key, "", "", input, 403)
	k.AllowUserJWT = true
	x.save("PUT", "keys/"+id, k)
	x.do("POST", "/v1/token", key, "", "", input, 403, "X-MeterGate-Application", "other")
	x.do("POST", "/v1/token", key, "", "", map[string]string{"user_id": "U1", "feature": "other"}, 403)
	x.do("POST", "/v1/token", key, "", "", map[string]string{"feature": "explain"}, 400)
	issued := x.do("POST", "/v1/token", key, "", "", input, 200)
	token := str(issued["access_token"])
	if issued["expires_in"] != float64(300) || token == "" {
		t.Fatal("expected a five-minute user JWT")
	}
	x.do("POST", path, key, "direct", "", body, 200, headers...)
	x.do("POST", path, token, "delegated", "", body, 200)
	for requestID, mode := range map[string]string{"direct": "application", "delegated": "jwt"} {
		row := obj(x.do("GET", "/admin/apps/test/requests/"+requestID, "", "", "", nil, 200)["request"])
		if row["key_id"] != id || row["member"] != "U1" || row["feature"] != "explain" || row["access_mode"] != mode {
			t.Fatal("incorrect application key, identity or access mode")
		}
	}
	x.do("GET", "/v1/models", token, "", "", nil, 200)
	x.do("POST", path, token, "wrong-user", "", body, 403, "X-External-User-Id", "U2")
	x.do("POST", path, token, "wrong-feature", "", body, 403, "X-Feature-Code", "other")
	x.do("POST", path, token, "", "", body, 400)
	x.do("POST", "/v1/token", token, "", "", input, 403)
	for _, restricted := range []string{"/v1/images/generations", "/native/mock/chat"} {
		x.do("POST", restricted, token, "restricted", "", body, 403)
	}
	k.AllowUserJWT = false
	x.save("PUT", "keys/"+id, k)
	x.do("POST", "/v1/token", key, "", "", input, 403)
	x.do("GET", "/v1/models", token, "", "", nil, 403)
	x.do("POST", path, key, "still-direct", "", body, 200, headers...)
	k.AllowUserJWT, k.Features, k.Aliases = true, nil, nil
	x.save("PUT", "keys/"+id, k)
	x.do("GET", "/v1/models", token, "", "", nil, 403)
	fresh := x.exchange(key)
	x.do("GET", "/v1/models", fresh, "", "", nil, 200)
	k.Disabled = true
	x.save("PUT", "keys/"+id, k)
	x.do("GET", "/v1/models", fresh, "", "", nil, 403)
	x.do("POST", "/v1/token", key, "", "", input, 403)
}

func TestAccessFlow(t *testing.T) {
	t.Setenv("MG_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Session-Id") == "" || r.Header.Get("X-Session-Id") == "test-session" {
			t.Error("credential or session not isolated")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"OK"}}]}

data: {"choices":[],"usage":{"prompt_tokens":1000,"prompt_cache_hit_tokens":800,"completion_tokens":100}}

data: [DONE]

`)
	}))
	defer mock.Close()
	t.Setenv("MOCK_SECRET", "fixture")
	providers := map[string]Provider{}
	rate := int64(100)
	for _, id := range []string{"a", "b"} {
		providers[id] = Provider{Supplier: "mock", Model: id, Kind: "chat", Lane: "paid", Cap: 1000, Path: "/chat", Input: 500, Output: 1000, CacheRead: &rate, CacheHint: "session"}
	}
	x := newAccessFixture(t, providers, map[string]Supplier{"mock": {Name: "mock", BaseURL: mock.URL, KeyEnv: "MOCK_SECRET"}}, mock.Client())
	x.exercise()
	var n int
	check(x.s.pool.QueryRow(context.Background(), "select count(*) from attempts where cached_units=800 and cost=280").Scan(&n))
	if n != 4 {
		t.Fatal("cached rate calculation")
	}
	// Application admins may inspect usage but never learn upstream prices.
	x.do("PUT", "/admin/administrators/operator", "", "", "", map[string]string{"Role": "application", "App": "test", "Password": "Temporary!123"}, 200)
	x.do("POST", "/admin/login", "", "", "", map[string]string{"Username": "operator", "Password": "Temporary!123"}, 200)
	x.do("POST", "/admin/password", "", "", "", map[string]string{"Current": "Temporary!123", "Password": "AnotherSecret!123"}, 200)
	rows := list(x.do("GET", "/admin/apps/test/records/usage?by=key", "", "", "", nil, 200)["items"])
	if len(rows) != 2 || obj(rows[0])["cost"] != nil || obj(rows[0])["savings"] != nil {
		t.Fatal("application cost isolation")
	}
	memberRows := list(x.do("GET", "/admin/apps/test/records/usage?member=U1&period=all", "", "", "", nil, 200)["items"])
	if len(memberRows) != 1 || obj(memberRows[0])["input"] != float64(4000) || obj(memberRows[0])["output"] != float64(400) || obj(memberRows[0])["cached"] != float64(3200) {
		t.Fatal("member totals", memberRows)
	}
	for _, field := range costColumns {
		if _, ok := obj(memberRows[0])[field]; ok {
			t.Fatal("member costs leaked", field)
		}
	}
	x.do("GET", "/admin/apps/other/records/usage", "", "", "", nil, 403)
	config := x.do("GET", "/admin/configuration", "", "", "", nil, 200)
	for _, m := range obj(config["models"]) {
		if obj(m)["CacheRead"] != nil || obj(m)["Input"] != nil {
			t.Fatal("rate disclosure")
		}
	}
	for _, k := range obj(obj(obj(config["apps"])["test"])["Keys"]) {
		if obj(obj(k)["Policy"])["MonthlyCost"] != float64(0) || obj(k)["Hash"] != nil {
			t.Fatal("secret or cost disclosure")
		}
	}
	bad := keyInput{Name: "unrouted", Features: []string{"explain"}, Aliases: []string{"public"}, Policy: Policy{Mode: "agent", Owner: "U1", Lanes: []string{"pass"}, Expires: time.Now().Unix() + 600, Concurrency: 1}}
	x.do("POST", "/admin/apps/test/keys", "", "", "", versioned[keyInput]{Revision: x.s.state.Load().revision, Value: bad}, 400)

}
