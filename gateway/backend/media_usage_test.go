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

func TestMediaUsageCycle(t *testing.T) {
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
	for _, file := range []string{"../db/001.sql", "../db/002-text-nodes.sql"} {
		raw, e := os.ReadFile(file)
		check(e)
		exec(string(raw))
	}
	t.Setenv("CYCLE_CALL", strings.Repeat("call", 10))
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
	features := map[string]Feature{}
	for id := range aliases {
		features[id] = Feature{Name: id, Lane: "free", Limit: 4, Daily: 1e7, Routes: map[string][]string{id: {id}}}
	}
	features["stream"] = features["chat"]
	grantAliases := []string{}
	for id := range aliases {
		grantAliases = append(grantAliases, id)
	}
	nativeKey := "native-test-key"
	a := App{Name: "Demo", KeyEnv: "CYCLE_CALL", Daily: 1e7, UserDaily: 1e7, Limit: 8, UserLimit: 4, Features: features, Grants: grantAliases, NativeSuppliers: []string{"fixture"}, Keys: map[string]AccessKey{"native": {Name: "Native", Hash: digestToken(nativeKey), Native: true}}}
	s := &Server{Config: Config{Apps: map[string]App{"demo": a}, Providers: providers, Suppliers: map[string]Supplier{"fixture": {Name: "Fixture", BaseURL: mock.URL, KeyEnv: "CYCLE_VENDOR"}}, Aliases: aliases}, pool: pool, client: mock.Client()}
	router := s.router()
	spool = t.TempDir()
	do := func(path, user, feature, id, body, key string, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "POST"
		if strings.HasPrefix(path, "/v1/tasks/") && !strings.HasSuffix(path, "/cancel") || strings.HasPrefix(path, "/v1/assets/") || strings.HasPrefix(path, "/native/") && body == "" {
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
	appKey := os.Getenv("CYCLE_CALL")
	jsonOf := func(w *httptest.ResponseRecorder) map[string]any {
		var out map[string]any
		check(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	wait := func(user, id string) map[string]any {
		t.Helper()
		for i := 0; i < 120; i++ {
			v := jsonOf(do("/v1/tasks/"+id, user, "", "", "", appKey, 200))
			if v["status"] == "running" {
				s.pollMediaJob("demo", id)
			}
			if has([]string{"succeeded", "failed", "cancelled", "review"}, str(v["state"])) {
				return v
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("task timeout")
		return nil
	}
	image := func(id, user, feature, alias string, count int) {
		body := fmt.Sprintf(`{"model":%q,"prompt":"image","count":%d,"size":"2048x2048"}`, alias, count)
		do("/v1/images/generations", user, feature, id, body, appKey, 202)
		v := wait(user, id)
		if v["status"] != "succeeded" {
			t.Fatalf("image: %v", v)
		}
	}
	videoCall := func(id, user, feature, alias string) {
		body := fmt.Sprintf(`{"model":%q,"prompt":"video","duration_seconds":5,"resolution":"1080p","aspect_ratio":"16:9"}`, alias)
		do("/v1/videos/generations", user, feature, id, body, appKey, 202)
		v := wait(user, id)
		if v["status"] != "succeeded" {
			t.Fatalf("video: %v", v)
		}
	}
	image("image1", "u", "volc-image", "volc-image", 1)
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
	image("ali1", "u", "ali-image", "ali-image", 1)
	videoCall("ali2", "u", "ali-video", "ali-video")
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
	for _, alias := range []string{"speech", "volc-speech", "ali-speech"} {
		do("/v1/audio/speech", "u", alias, "voice-"+alias, fmt.Sprintf(`{"model":%q,"voice":"voice","input":"hello","response_format":"auto"}`, alias), appKey, 202)
		if v := wait("u", "voice-"+alias); v["status"] != "succeeded" {
			t.Fatal(v)
		}
	}
	body := `{"model":"chat","messages":[{"role":"user","content":"hi"}],"stream":true}`
	w := do("/v1/chat/completions", "stream-user", "stream", "s1", body, appKey, 200)
	data, _ := io.ReadAll(w.Result().Body)
	if !strings.Contains(string(data), "[DONE]") || !strings.Contains(string(data), "prompt_tokens") {
		t.Fatal(string(data))
	}
	do("/v1/chat/completions", "stream-user", "stream", "s1", body, appKey, 200)
	do("/v1/chat/completions", "stream-user", "stream", "s2", strings.Replace(body, "hi", "interrupt", 1), appKey, 200)
	var state string
	check(pool.QueryRow(ctx, "select state from requests where id='s2'").Scan(&state))
	if state != "review" {
		t.Fatal(state)
	}
	do("/native/fixture/volc-image", "u", "volc-image", "native1", `{"model":"volc-image","prompt":"x","size":"2048x2048","response_format":"url"}`, nativeKey, 200)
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
	do("/native/fixture/volc-video/"+vendor, "other", "", "", "", nativeKey, 404)
	do("/v1/tasks/image1", "other", "", "", "", appKey, 404)
	result := wait("u", "image1")
	asset := obj(list(result["assets"])[0])["asset_id"].(string)
	do("/v1/assets/"+asset, "u", "", "", "", appKey, 302)
	do("/v1/assets/"+asset, "other", "", "", "", appKey, 404)
}
