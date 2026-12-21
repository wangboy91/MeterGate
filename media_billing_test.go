package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMediaBillingCycle(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(dsn)
	check(e)
	schema := fmt.Sprintf("cycle_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer pool.Close()
	exec := func(sql string) { _, e := pool.Exec(ctx, sql); check(e) }
	exec("create schema " + schema)
	defer exec("drop schema " + schema + " cascade")
	for _, file := range []string{"db/001.sql", "db/002.sql", "db/003.sql", "db/004.sql"} {
		raw, e := os.ReadFile(file)
		check(e)
		exec(string(raw))
	}
	t.Setenv("CYCLE_CALL", strings.Repeat("call", 10))
	t.Setenv("CYCLE_FIN", strings.Repeat("fin", 12))
	t.Setenv("CYCLE_VENDOR", "mock-only")
	var serial atomic.Int64
	var cancelled sync.Map
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-only" && r.Header.Get("X-Api-Key") != "mock-only" {
			t.Error("wrong credential")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/cancel") {
			cancelled.Store(strings.TrimSuffix(r.URL.Path, "/cancel"), true)
			fmt.Fprint(w, `"cancelled"`)
			return
		}
		if r.Method == "GET" {
			if _, ok := cancelled.Load(r.URL.Path); ok {
				fmt.Fprint(w, `{"output":{"task_status":"CANCELED"}}`)
				return
			}
			switch {
			case strings.Contains(r.URL.Path, "ali-image"):
				fmt.Fprint(w, `{"output":{"task_status":"SUCCEEDED","results":[{"url":"https://assets.example/a.png"}]},"usage":{"image_count":1}}`)
			case strings.Contains(r.URL.Path, "ali-video"):
				fmt.Fprint(w, `{"output":{"task_status":"SUCCEEDED","video_url":"https://assets.example/a.mp4"},"usage":{"duration":5,"SR":1080}}`)
			case strings.Contains(r.URL.Path, "volc-video"):
				fmt.Fprint(w, `{"status":"succeeded","content":{"video_url":"https://assets.example/v.mp4"},"duration":5,"resolution":"1080p"}`)
			default:
				http.Error(w, "unknown task", 404)
			}
			return
		}
		var m map[string]any
		decoder := json.NewDecoder(r.Body)
		decoder.UseNumber()
		check(decoder.Decode(&m))
		switch r.URL.Path {
		case "/chat":
			if m["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
				if strings.Contains(string(encoded(m)), "interrupt") {
					return
				}
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1500,\"completion_tokens\":500,\"prompt_tokens_details\":{\"cached_tokens\":0}}}\n\ndata: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1500,"completion_tokens":500}}`)
		case "/volc-image":
			if n := obj(m["sequential_image_generation_options"])["max_images"]; n != nil && integer(n) == 2 {
				fmt.Fprint(w, `{"data":[{"url":"https://assets.example/1.png","size":"2048x2048"},{"url":"https://assets.example/2.png","size":"2048x2048"}]}`)
			} else {
				fmt.Fprint(w, `{"data":[{"url":"https://assets.example/1.png","size":"2048x2048"}]}`)
			}
		case "/volc-video":
			fmt.Fprintf(w, `{"id":"volc-video-%d"}`, serial.Add(1))
		case "/ali-image":
			if r.Header.Get("X-DashScope-Async") != "enable" {
				t.Error("missing async header")
			}
			fmt.Fprintf(w, `{"output":{"task_id":"ali-image-%d","task_status":"PENDING"}}`, serial.Add(1))
		case "/ali-video":
			fmt.Fprintf(w, `{"output":{"task_id":"ali-video-%d","task_status":"PENDING"}}`, serial.Add(1))
		case "/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(w, "test-audio")
		case "/volc-speech":
			if r.Header.Get("X-Api-Resource-Id") != "test-resource" {
				t.Error("resource header missing")
			}
			fmt.Fprintln(w, `{"code":0,"data":"YWJj"}`)
			fmt.Fprintln(w, `{"code":20000000}`)
		case "/ali-speech":
			fmt.Fprint(w, `{"output":{"audio":{"url":"https://assets.example/a.wav"}},"usage":{"characters":5}}`)
		default:
			http.Error(w, "unhandled", 404)
		}
	}))
	defer mock.Close()
	provider := func(id, kind, proto string) Provider {
		return Provider{Name: id, Supplier: "fixture", Model: id, Kind: kind, Protocol: proto, Path: "/" + id, Lane: "free", Cap: 1000, Input: 5, Output: 10, Voices: map[string]string{"voice": "example"}, MaxCount: 2, ResourceID: "test-resource"}
	}
	providers := map[string]Provider{"chat": provider("chat", "chat", "openai-chat"), "volc-image": provider("volc-image", "image", "volc-image"), "volc-video": provider("volc-video", "video", "volc-video"), "ali-image": provider("ali-image", "image", "ali-image"), "ali-video": provider("ali-video", "video", "ali-video"), "speech": provider("speech", "speech", "openai-speech"), "volc-speech": provider("volc-speech", "speech", "volc-speech"), "ali-speech": provider("ali-speech", "speech", "ali-speech")}
	aliases := map[string]Alias{}
	for id, p := range providers {
		aliases[id] = Alias{Name: id, Kind: p.Kind, Models: []string{id}}
	}
	feature := func(name, currency, mode, alias string, price int64) Feature {
		return Feature{Name: name, Currency: currency, DebitMode: mode, Price: price, Lane: "free", Limit: 4, Daily: 1e7, Routes: map[string][]string{alias: {alias}}}
	}
	features := map[string]Feature{}
	for _, id := range []string{"volc-image", "ali-image", "ali-video", "volc-video"} {
		features[id] = feature(id, "creative", "pre", id, 4)
	}
	for _, id := range []string{"speech", "volc-speech", "ali-speech"} {
		features[id] = feature(id, "voice", "post", id, 6)
	}
	combo := feature("combo", "creative", "pre", "chat", 60)
	combo.Order = true
	combo.Required = []string{"chat", "image", "video"}
	combo.Routes["volc-image"] = []string{"volc-image"}
	combo.Routes["volc-video"] = []string{"volc-video"}
	combo.Rates = []Rate{{Metric: "input_token", Milli: 2}, {Metric: "output_token", Milli: 4}, {Metric: "image", Spec: "2048x2048", Milli: 4000}, {Metric: "video_second", Spec: "1080p", Milli: 6000}}
	features["combo"] = combo
	features["stream"] = feature("stream", "general", "pre", "chat", 20)
	over := feature("overrun", "general", "pre", "chat", 2)
	over.PerK = 5
	features["overrun"] = over
	internal := feature("internal", "creative", "pre", "chat", 10)
	internal.Order = true
	internal.Required = []string{"business_event"}
	internal.Rates = []Rate{{Metric: "business_event", Spec: "export", Milli: 2000}}
	features["internal"] = internal
	metered := feature("meter", "general", "meter", "chat", 0)
	features["meter"] = metered
	video := features["volc-video"]
	video.Price = 40
	video.Rates = []Rate{{Metric: "video_second", Spec: "1080p", Milli: 6000}}
	features["volc-video"] = video
	grantAliases := []string{}
	for id := range aliases {
		grantAliases = append(grantAliases, id)
	}
	nativeKey := "native-test-key"
	a := App{Name: "Demo", KeyEnv: "CYCLE_CALL", FinanceEnv: "CYCLE_FIN", Daily: 1e7, UserDaily: 1e7, Limit: 8, UserLimit: 4, Features: features, Grants: grantAliases, NativeSuppliers: []string{"fixture"}, PointTypes: map[string]PointType{"general": {Name: "General"}, "creative": {Name: "Creative"}, "voice": {Name: "Voice", CreditLimit: 10}}, Keys: map[string]AccessKey{"native": {Name: "Native", Hash: digestToken(nativeKey), Native: true}}}
	s := &Server{Config: Config{Apps: map[string]App{"demo": a}, Providers: providers, Suppliers: map[string]Supplier{"fixture": {Name: "Fixture", BaseURL: mock.URL, KeyEnv: "CYCLE_VENDOR"}}, Aliases: aliases}, pool: pool, client: mock.Client()}
	router := s.router()
	spool = t.TempDir()
	do := func(path, user, feature, id, body, key string, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "POST"
		if strings.HasPrefix(path, "/v1/tasks/") && !strings.HasSuffix(path, "/cancel") || strings.HasPrefix(path, "/v1/wallet") || strings.HasPrefix(path, "/v1/assets/") || strings.HasPrefix(path, "/native/") && body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-External-User-Id", user)
		req.Header.Set("X-Feature-Code", feature)
		req.Header.Set("Idempotency-Key", id)
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, "/native/") {
			alias := "volc-image"
			if strings.Contains(path, "volc-video") {
				alias = "volc-video"
			}
			req.Header.Set("X-Model-Alias", alias)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", path, id, w.Code, w.Body.String())
		}
		return w
	}
	appKey, finance := os.Getenv("CYCLE_CALL"), os.Getenv("CYCLE_FIN")
	jsonOf := func(w *httptest.ResponseRecorder) map[string]any {
		var out map[string]any
		check(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	grant := func(user, currency, id string, n int) {
		do("/v1/grants", user, "", id, fmt.Sprintf(`{"amount":%d,"currency":%q}`, n, currency), finance, 200)
	}
	balance := func(user, currency string, n float64) {
		t.Helper()
		v := jsonOf(do("/v1/wallet?currency="+currency, user, "", "", "", finance, 200))
		if v["balance"] != n {
			t.Fatalf("%s %s balance %v want %v", user, currency, v["balance"], n)
		}
	}
	wait := func(user, id string) map[string]any {
		t.Helper()
		for i := 0; i < 120; i++ {
			v := jsonOf(do("/v1/tasks/"+id, user, "", "", "", appKey, 200))
			if v["status"] == "running" {
				s.pollMediaJob("demo", id)
			}
			if has([]string{"paid", "done", "released", "review"}, str(v["state"])) {
				return v
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("task timeout")
		return nil
	}
	image := func(id, user, feature, alias, parent string, count int) {
		body := fmt.Sprintf(`{"model":%q,"prompt":"image","count":%d,"size":"2048x2048","order_id":%q}`, alias, count, parent)
		do("/v1/images/generations", user, feature, id, body, appKey, 202)
		v := wait(user, id)
		if v["status"] != "succeeded" {
			t.Fatalf("image: %v", v)
		}
	}
	videoCall := func(id, user, feature, alias, parent string) {
		body := fmt.Sprintf(`{"model":%q,"prompt":"video","duration_seconds":5,"resolution":"1080p","aspect_ratio":"16:9","order_id":%q}`, alias, parent)
		do("/v1/videos/generations", user, feature, id, body, appKey, 202)
		v := wait(user, id)
		if v["status"] != "succeeded" {
			t.Fatalf("video: %v", v)
		}
	}
	grant("u", "creative", "gift-creative", 100)
	grant("u", "voice", "gift-voice", 30)
	image("image1", "u", "volc-image", "volc-image", "", 1)
	balance("u", "creative", 96)
	do("/v1/videos/generations", "u", "volc-video", "video1", `{"model":"volc-video","prompt":"video","duration_seconds":5,"resolution":"1080p","aspect_ratio":"16:9"}`, appKey, 202)
	for i := 0; i < 100; i++ {
		var stage string
		check(pool.QueryRow(ctx, "select state from media_jobs where id='video1'").Scan(&stage))
		if stage == "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.changeConfig(ctx, "fixture", "", "model.disable", "volc-video", s.state.Load().revision, func(c *Config) {
		p := c.Providers["volc-video"]
		p.Disabled = true
		p.Path = "/changed"
		c.Providers["volc-video"] = p
	})
	restarted := &Server{pool: pool, client: mock.Client()}
	restarted.loadConfiguration()
	restarted.pollMediaJob("demo", "video1")
	v := wait("u", "video1")
	if v["status"] != "succeeded" {
		t.Fatal("pinned media did not recover", v)
	}
	s.changeConfig(ctx, "fixture", "", "model.restore", "volc-video", s.state.Load().revision, func(c *Config) { c.Providers["volc-video"] = providers["volc-video"] })
	balance("u", "creative", 66)
	image("ali1", "u", "ali-image", "ali-image", "", 1)
	videoCall("ali2", "u", "ali-video", "ali-video", "")
	balance("u", "creative", 58)
	do("/v1/videos/generations", "u", "ali-video", "cancel-video", `{"model":"ali-video","prompt":"x","duration_seconds":5,"resolution":"1080p","aspect_ratio":"16:9"}`, appKey, 202)
	for i := 0; i < 100; i++ {
		var stage string
		check(pool.QueryRow(ctx, "select state from media_jobs where id='cancel-video'").Scan(&stage))
		if stage == "running" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	do("/v1/tasks/cancel-video/cancel", "u", "", "cancel-id", `{}`, appKey, 200)
	s.pollMediaJob("demo", "cancel-video")
	if v := wait("u", "cancel-video"); v["status"] != "cancelled" {
		t.Fatal("cancel not confirmed", v)
	}
	balance("u", "creative", 58)
	for _, alias := range []string{"speech", "volc-speech", "ali-speech"} {
		do("/v1/audio/speech", "u", alias, "voice-"+alias, fmt.Sprintf(`{"model":%q,"voice":"voice","input":"hello","response_format":"auto"}`, alias), appKey, 202)
		if v := wait("u", "voice-"+alias); v["status"] != "succeeded" {
			t.Fatal(v)
		}
	}
	balance("u", "voice", 12)
	do("/v1/audio/speech", "debt", "speech", "debt-call", `{"model":"speech","voice":"voice","input":"hello"}`, appKey, 202)
	wait("debt", "debt-call")
	balance("debt", "voice", -6)
	grant("debt", "voice", "repay", 4)
	balance("debt", "voice", -2)
	do("/v1/refunds", "debt", "", "refund", `{"reference":"debt-call","currency":"voice"}`, finance, 200)
	balance("debt", "voice", 4)
	grant("combo-user", "creative", "combo-gift", 100)
	do("/v1/orders", "combo-user", "combo", "o", `{}`, appKey, 200)
	do("/v1/chat/completions", "combo-user", "combo", "chat-child", `{"model":"chat","messages":[{"role":"user","content":"hi"}],"order_id":"o"}`, appKey, 200)
	image("image-child", "combo-user", "combo", "volc-image", "o", 2)
	videoCall("video-child", "combo-user", "combo", "volc-video", "o")
	do("/v1/orders/finish", "combo-user", "combo", "finish", `{"order_id":"o","delivered":true}`, appKey, 200)
	balance("combo-user", "creative", 57)
	do("/v1/orders/finish", "combo-user", "combo", "finish", `{"order_id":"o","delivered":true}`, appKey, 200)
	balance("combo-user", "creative", 57)
	do("/v1/refunds", "combo-user", "", "combo-refund", `{"reference":"o"}`, finance, 200)
	balance("combo-user", "creative", 100)
	grant("internal-user", "creative", "internal-gift", 10)
	do("/v1/orders", "internal-user", "internal", "internal-order", `{}`, appKey, 200)
	do("/v1/orders/items", "internal-user", "internal", "internal-item", `{"order_id":"internal-order","code":"export","quantity":2}`, appKey, 200)
	do("/v1/orders/items", "internal-user", "internal", "internal-item", `{"order_id":"internal-order","code":"export","quantity":2}`, appKey, 200)
	do("/v1/orders/finish", "internal-user", "internal", "internal-finish", `{"order_id":"internal-order","delivered":true}`, appKey, 200)
	balance("internal-user", "creative", 6)
	grant("over-user", "general", "over-gift", 20)
	v2 := jsonOf(do("/v1/chat/completions", "over-user", "overrun", "over1", `{"model":"chat","messages":[{"role":"user","content":"hello"}]}`, appKey, 200))
	if obj(v2["metergate"])["state"] != "review" {
		t.Fatal("over budget was silently charged", v2)
	}
	balance("over-user", "general", 18)
	do("/v1/settlements", "over-user", "", "over-settle", `{"reference":"over1"}`, finance, 200)
	balance("over-user", "general", 10)
	grant("stream-user", "general", "stream-gift", 40)
	body := `{"model":"chat","messages":[{"role":"user","content":"hi"}],"stream":true}`
	w := do("/v1/chat/completions", "stream-user", "stream", "s1", body, appKey, 200)
	data, _ := io.ReadAll(w.Result().Body)
	if !strings.Contains(string(data), "[DONE]") || !strings.Contains(string(data), "prompt_tokens") {
		t.Fatal(string(data))
	}
	balance("stream-user", "general", 20)
	do("/v1/chat/completions", "stream-user", "stream", "s1", body, appKey, 200)
	balance("stream-user", "general", 20)
	do("/v1/chat/completions", "stream-user", "stream", "s2", strings.Replace(body, "hi", "interrupt", 1), appKey, 200)
	balance("stream-user", "general", 0)
	var state string
	check(pool.QueryRow(ctx, "select state from operations where id='s2'").Scan(&state))
	if state != "review" {
		t.Fatal(state)
	}
	do("/v1/chat/completions", "meter-only", "meter", "meter1", `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`, appKey, 200)
	balance("meter-only", "general", 0)
	do("/native/fixture/volc-image", "u", "volc-image", "native1", `{"model":"volc-image","prompt":"x","size":"2048x2048","response_format":"url"}`, nativeKey, 200)
	balance("u", "creative", 54)
	do("/native/fixture/volc-image", "u", "volc-image", "forbidden-native", `{"model":"volc-image","prompt":"x","size":"2048x2048"}`, appKey, 403)
	nativeVideo := jsonOf(do("/native/fixture/volc-video", "u", "volc-video", "native-video", `{"model":"volc-video","content":[{"type":"text","text":"x"}],"duration":5,"resolution":"1080p","ratio":"16:9"}`, nativeKey, 200))
	vendor := str(nativeVideo["id"])
	if vendor == "" {
		t.Fatal("raw video id missing")
	}
	rawQuery := jsonOf(do("/native/fixture/volc-video/"+vendor, "u", "", "", "", nativeKey, 200))
	if rawQuery["status"] != "succeeded" {
		t.Fatal("native raw status", rawQuery)
	}
	balance("u", "creative", 24)
	do("/native/fixture/volc-video/"+vendor, "other", "", "", "", nativeKey, 404)
	do("/v1/tasks/image1", "other", "", "", "", appKey, 404)
	result := wait("u", "image1")
	asset := obj(list(result["assets"])[0])["asset_id"].(string)
	do("/v1/assets/"+asset, "u", "", "", "", appKey, 302)
	do("/v1/assets/"+asset, "other", "", "", "", appKey, 404)
}
