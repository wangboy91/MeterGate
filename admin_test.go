package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAdminHotConfiguration(t *testing.T) {
	database := os.Getenv("TEST_DATABASE_URL")
	if database == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(database)
	check(e)
	schema := fmt.Sprintf("admin_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer pool.Close()
	exec := func(q string) { _, e := pool.Exec(ctx, q); check(e) }
	exec("create schema " + schema)
	defer exec("drop schema " + schema + " cascade")
	for _, file := range []string{"db/001.sql", "db/002.sql", "db/003.sql", "db/004.sql"} {
		b, e := os.ReadFile(file)
		check(e)
		exec(string(b))
	}
	t.Setenv("MG_ADMIN_USER", "root")
	t.Setenv("MG_ADMIN_PASSWORD", "Temporary!123")
	t.Setenv("MG_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		check(json.NewDecoder(r.Body).Decode(&b))
		wantKey := "Bearer fake-provider-key"
		if b["model"] == "second" {
			wantKey = "Bearer another-provider-key"
		}
		if r.Header.Get("Authorization") != wantKey {
			t.Error("incorrect upstream credential")
		}
		if r.URL.Path == "/limited" {
			w.WriteHeader(429)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":20,"completion_tokens":10}}`, b["model"])
	}))
	defer mock.Close()
	s := &Server{Config: Config{Apps: map[string]App{}, Providers: map[string]Provider{}}, pool: pool, client: mock.Client()}
	router := s.router()
	var cookie *http.Cookie
	var revision int64 = 1
	request := func(method, path string, body any, auth string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(string(encoded(body))))
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		r.Header.Set("Idempotency-Key", "initial-grant")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d: %s", method, path, w.Code, w.Body.String())
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == "mg_admin" {
				cookie = c
			}
		}
		var out map[string]any
		if len(w.Body.Bytes()) > 0 {
			if strings.HasPrefix(w.Body.String(), "[") {
				var items []map[string]any
				check(json.Unmarshal(w.Body.Bytes(), &items))
				out = map[string]any{"items": items}
			} else {
				check(json.Unmarshal(w.Body.Bytes(), &out))
			}
		}
		return out
	}
	login := func(user, p string) {
		cookie = nil
		request("POST", "/admin/login", map[string]string{"Username": user, "Password": p}, "", 200)
	}
	change := func(old, new string) {
		request("POST", "/admin/password", map[string]string{"Current": old, "Password": new}, "", 200)
	}
	save := func(path string, value any, want int) {
		t.Helper()
		out := request("PUT", path, map[string]any{"Revision": revision, "Value": value}, "", want)
		if want == 200 {
			revision = int64(out["revision"].(float64))
		}
	}
	login("root", "Temporary!123")
	request("GET", "/admin/configuration", nil, "", 403)
	change("Temporary!123", "RootPassword!234")
	save("/admin/platform/suppliers/shared", supplierInput{Name: "Shared", BaseURL: mock.URL, Secret: "fake-provider-key"}, 200)
	model := Provider{Name: "first", Supplier: "shared", Model: "first", Kind: "chat", Protocol: "openai-chat", Path: "/v1/chat/completions", Lane: "free", Cap: 1000, Input: 10, Output: 20}
	save("/admin/platform/models/first", model, 200)
	save("/admin/platform/suppliers/another", supplierInput{Name: "Another", BaseURL: mock.URL, Secret: "another-provider-key"}, 200)
	model.Name = "second"
	model.Model = "second"
	model.Supplier = "another"
	save("/admin/platform/models/second", model, 200)
	save("/admin/platform/aliases/chat", Alias{Name: "Chat", Kind: "chat", Models: []string{"first", "second"}}, 200)
	for _, id := range []string{"a", "b"} {
		save("/admin/platform/apps/"+id, appInput{Name: id, Grants: []string{"chat"}, Daily: 100000, UserDaily: 100000, Limit: 4, UserLimit: 4}, 200)
	}
	request("PUT", "/admin/administrators/operator", map[string]any{"Role": "application", "App": "a", "Password": "InitialPassword123"}, "", 200)
	save("/admin/apps/b/features/explain", featureInput{Name: "Explain", Lane: "free", Daily: 100000, Price: 3, Limit: 2}, 200)
	save("/admin/apps/b/routes/explain", routeInput{Alias: "chat", Order: []string{"first", "second"}}, 200)
	platformCookie := cookie
	login("operator", "InitialPassword123")
	change("InitialPassword123", "ChangedPassword123")
	config := request("GET", "/admin/configuration", nil, "", 200)
	if strings.Contains(string(encoded(config)), "Ciphertext") || strings.Contains(string(encoded(config)), "fake-provider-key") || strings.Contains(string(encoded(config)), "\"Daily\"") || strings.Contains(string(encoded(config)), "\"Input\":") {
		t.Fatal("sensitive config leaked")
	}
	if _, ok := config["apps"].(map[string]any)["b"]; ok {
		t.Fatal("cross application config")
	}
	save("/admin/platform/aliases/chat", Alias{Name: "Changed", Kind: "chat"}, 403)
	save("/admin/apps/b/routes/explain", routeInput{Alias: "chat", Order: []string{"second"}}, 403)
	save("/admin/apps/a/features/explain", featureInput{Name: "Explain", Price: 3, Limit: 2, Lane: "paid"}, 200)
	quote := request("POST", "/admin/apps/a/features/explain/quote", map[string]any{"Kind": "chat", "Input": 20, "Output": 10}, "", 200)
	if quote["points"] != float64(3) || quote["currency"] != "general" {
		t.Fatalf("fixed-price quote: %v", quote)
	}
	if s.state.Load().apps["a"].Features["explain"].Lane != "free" {
		t.Fatal("application changed cost lane")
	}
	save("/admin/apps/a/routes/explain", routeInput{Alias: "chat", Order: []string{"first", "second"}}, 200)
	result := request("POST", "/admin/apps/a/keys", versioned[keyInput]{Revision: revision, Value: keyInput{Name: "business", Features: []string{"explain"}, Aliases: []string{"chat"}}}, "", 200)
	revision = int64(result["revision"].(float64))
	key := result["token"].(string)
	keyID := result["id"].(string)
	request("POST", "/admin/apps/a/wallet/u/grants", map[string]any{"Amount": 30}, "", 200)
	request("GET", "/admin/apps/b/records/attempts", nil, "", 403)
	callAs := func(id, want, user, feature, expectedApp string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"chat","messages":[{"role":"user","content":"x"}]}`))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", id)
		r.Header.Set("X-External-User-Id", user)
		r.Header.Set("X-Feature-Code", feature)
		r.Header.Set("X-MeterGate-Application", expectedApp)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || (want != "" && !strings.Contains(w.Body.String(), `"content":"`+want+`"`)) {
			t.Fatalf("call %s: %d %s", id, w.Code, w.Body.String())
		}
		var parsed map[string]any
		check(json.Unmarshal(w.Body.Bytes(), &parsed))
		return parsed
	}
	call := func(id, want string) { callAs(id, want, "u", "explain", "a", 200) }
	callAs("wrong-app", "", "u", "explain", "b", 403)
	var count int
	check(pool.QueryRow(ctx, "select count(*) from request_logs where app='a'").Scan(&count))
	if count != 0 {
		t.Fatal("unexpected log")
	}
	request("PUT", "/admin/apps/a/log-policy", map[string]any{"Revision": revision, "Value": map[string]any{"Policy": LogPolicy{Mode: "stats", Days: 7}, "Rules": []LogRule{{Feature: "explain", Alias: "chat", Policy: LogPolicy{Mode: "content", Days: 1}}}}}, "", 200)
	revision++
	call("one", "first")
	detail := request("GET", "/admin/apps/a/logs/one", nil, "", 200)
	if detail["mode"] != "content" || !strings.Contains(detail["response"].(string), "first") {
		t.Fatal("content logging")
	}
	trace := request("GET", "/admin/apps/a/requests/one", nil, "", 200)
	callInfo := trace["request"].(map[string]any)
	attempt := trace["attempts"].([]any)[0].(map[string]any)
	if callInfo["key_id"] == "" || callInfo["alias"] != "chat" || callInfo["points"] != float64(3) || callInfo["pricing"].(map[string]any)["Price"] != float64(3) || attempt["supplier"] != "shared" || attempt["input"] != float64(20) || attempt["output"] != float64(10) {
		t.Fatalf("incomplete trace: %v", trace)
	}
	if _, ok := attempt["cost"]; ok {
		t.Fatal("upstream cost leaked to application")
	}
	request("GET", "/admin/apps/b/requests/one", nil, "", 403)

	old := s.state.Load()
	save("/admin/apps/a/routes/explain", routeInput{Alias: "chat", Order: []string{"second", "first"}}, 200)
	call("two", "second")
	trace = request("GET", "/admin/apps/a/requests/two", nil, "", 200)
	if trace["attempts"].([]any)[0].(map[string]any)["supplier"] != "another" || trace["request"].(map[string]any)["key_id"] != callInfo["key_id"] {
		t.Fatal("route switch trace does not identify the new supplier and unchanged downstream key")
	}
	recent := request("GET", "/admin/apps/a/records/requests?feature=explain&alias=chat", nil, "", 200)["items"].([]map[string]any)
	if len(recent) != 2 || recent[0]["model"] != "second" || recent[1]["model"] != "first" {
		t.Fatalf("incorrect routing history: %v", recent)
	}
	if next := request("GET", "/admin/apps/a/records/requests?offset=1", nil, "", 200)["items"].([]map[string]any); len(next) != 1 || next[0]["id"] != "one" {
		t.Fatal("record offset did not advance")
	}
	exec("update request_logs set expires=now()-interval '1 second' where app='a' and id='one'")
	request("GET", "/admin/apps/a/logs/one", nil, "", 404)
	trace = request("GET", "/admin/apps/a/requests/one", nil, "", 200)
	if trace["log"] != nil || len(trace["events"].([]any)) == 0 {
		t.Fatal("expired content affected accounting trace")
	}
	if old.apps["a"].Features["explain"].Routes["chat"][0] != "first" || s.state.Load().apps["b"].Features["explain"].Routes["chat"][0] != "first" {
		t.Fatal("snapshot or app isolation")
	}
	request("PUT", "/admin/apps/a/routes/explain", versioned[routeInput]{Revision: revision - 1, Value: routeInput{Alias: "chat", Order: []string{"first", "second"}}}, "", 409)
	wallet := request("GET", "/admin/apps/a/wallet/u", nil, "", 200)
	if wallet["balance"] != float64(24) {
		t.Fatalf("balance: %v", wallet)
	}
	cookie = platformCookie
	save("/admin/platform/aliases/chat", Alias{Name: "Chat", Kind: "chat", Models: []string{"first"}}, 200)
	call("three", "first")
	request("POST", "/admin/apps/a/attempts/one/cost", map[string]any{"Attempt": 1, "Cost": 12, "Evidence": "mock invoice"}, "", 200)
	var confirmed int64
	check(pool.QueryRow(ctx, "select confirmed_cost from attempts where app='a' and id='one' and n=1").Scan(&confirmed))
	if confirmed != 12 {
		t.Fatal("confirmed cost")
	}
	wallet = request("GET", "/admin/apps/a/wallet/u", nil, "", 200)
	if wallet["balance"] != float64(21) {
		t.Fatal("cost reconciliation changed points")
	}
	// A definitive 429 must record both upstream attempts but settle the call only once.
	model.Path = "/limited"
	save("/admin/platform/models/second", model, 200)
	save("/admin/platform/aliases/chat", Alias{Name: "Chat", Kind: "chat", Models: []string{"first", "second"}}, 200)
	trace = request("GET", "/admin/apps/a/requests/three", nil, "", 200)
	if trace["attempts"].([]any)[0].(map[string]any)["cost"] == nil {
		t.Fatal("platform cannot see costs")
	}
	cookie = nil
	login("operator", "ChangedPassword123")
	save("/admin/apps/a/routes/explain", routeInput{Alias: "chat", Order: []string{"second", "first"}}, 200)
	call("fallback", "first")
	trace = request("GET", "/admin/apps/a/requests/fallback", nil, "", 200)
	attempts := trace["attempts"].([]any)
	if len(attempts) != 2 || attempts[0].(map[string]any)["status"] != float64(429) || attempts[1].(map[string]any)["status"] != float64(200) {
		t.Fatalf("missing fallback trace: %v", attempts)
	}
	if wallet = request("GET", "/admin/apps/a/wallet/u", nil, "", 200); wallet["balance"] != float64(18) {
		t.Fatal("fallback charged more than once")
	}
	save("/admin/apps/a/point-types/creative", PointType{Name: "Creative", CreditLimit: 10}, 200)
	save("/admin/apps/a/features/video-quote", featureInput{Name: "Video quote", Price: 60, Limit: 1, Currency: "creative", Rates: []Rate{{Metric: "video_second", Spec: "1080p", Milli: 6000}}}, 200)
	quote = request("POST", "/admin/apps/a/features/video-quote/quote", map[string]any{"Kind": "video", "Input": 5, "Spec": "1080p"}, "", 200)
	if quote["points"] != float64(30) || quote["currency"] != "creative" {
		t.Fatalf("video quote: %v", quote)
	}
	save("/admin/apps/a/features/post", featureInput{Name: "Post", Price: 5, Limit: 1, Currency: "creative", DebitMode: "post"}, 200)
	save("/admin/apps/a/routes/post", routeInput{Alias: "chat", Order: []string{"first"}}, 200)
	save("/admin/apps/a/keys/"+keyID, keyInput{Name: "business", Features: []string{"explain", "post"}, Aliases: []string{"chat"}}, 200)
	save("/admin/apps/a/log-policy", map[string]any{"Policy": LogPolicy{Mode: "off", Days: 7}, "Rules": []LogRule{{Feature: "explain", Alias: "chat", Policy: LogPolicy{Mode: "content", Days: 1}}}}, 200)
	callAs("post-debt", "first", "debt", "post", "a", 200)
	if replay := callAs("post-debt", "", "debt", "post", "a", 200); replay["replay"] != true {
		t.Fatal("post debit replay was not deduplicated")
	}
	listed := request("GET", "/admin/apps/a/records/members?q=debt", nil, "", 200)["items"].([]map[string]any)
	if len(listed) != 1 || listed[0]["currency"] != "creative" || listed[0]["balance"] != float64(-5) || listed[0]["lots"] != float64(0) {
		t.Fatalf("debt-only wallet missing: %v", listed)
	}
	if trace = request("GET", "/admin/apps/a/requests/post-debt", nil, "", 200); trace["log"] != nil || len(trace["attempts"].([]any)) != 1 {
		t.Fatal("logging disabled did not preserve exactly one accounting trace")
	}
	cookie = platformCookie

	var raw []byte
	check(pool.QueryRow(ctx, "select document from gateway_config").Scan(&raw))
	if strings.Contains(string(raw), "fake-provider-key") || strings.Contains(string(raw), key) {
		t.Fatal("plaintext secret stored")
	}
	reloaded := &Server{pool: pool, client: mock.Client()}
	reloaded.loadConfiguration()
	if reloaded.state.Load().revision != revision || reloaded.state.Load().providers["first"].secret != "fake-provider-key" {
		t.Fatal("persisted config not restored")
	}
	save("/admin/platform/apps/a", appInput{Name: "a", Daily: 100000, UserDaily: 100000, Limit: 4, UserLimit: 4, Grants: nil}, 200)
	if len(s.state.Load().document.Apps["a"].LogRules) != 0 {
		t.Fatal("revoking an alias left obsolete log rules")
	}
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"chat","messages":[{"role":"user","content":"x"}]}`))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Idempotency-Key", "revoked")
	r.Header.Set("X-External-User-Id", "u")
	r.Header.Set("X-Feature-Code", "explain")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("revoked: %d", w.Code)
	}
}
