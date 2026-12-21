package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFlow(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(url)
	check(e)
	schema := fmt.Sprintf("test_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(e)
	defer pool.Close()
	exec := func(q string) { _, err := pool.Exec(ctx, q); check(err) }
	exec("create schema " + schema)
	defer exec("drop schema " + schema + " cascade")
	ddl, e := os.ReadFile("db/001.sql")
	check(e)
	exec(string(ddl))
	ddl, e = os.ReadFile("db/002.sql")
	check(e)
	exec(string(ddl))
	ddl, e = os.ReadFile("db/003.sql")
	check(e)
	exec(string(ddl))
	ddl, e = os.ReadFile("db/004.sql")
	check(e)
	exec(string(ddl))
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("upstream key")
		}
		if r.URL.Path == "/speech" {
			w.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(w, "mock audio")
			return
		}
		if r.URL.Path == "/transcriptions" {
			fmt.Fprint(w, `{"text":"mock transcript"}`)
			return
		}
		if r.URL.Path == "/limited" {
			w.WriteHeader(429)
			return
		}
		if r.URL.Path == "/bad" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":50,"completion_tokens":50}}`)
	}))
	defer mock.Close()
	for _, k := range []string{"MG_CALL", "MG_FINANCE", "OTHER_CALL", "OTHER_FIN"} {
		t.Setenv(k, strings.Repeat(k, 8))
	}
	t.Setenv("MG_UPSTREAM", "test")
	s := Server{pool: pool, client: mock.Client()}
	b, e := os.ReadFile("config.example.json")
	check(e)
	check(json.Unmarshal(b, &s.Config))
	t.Setenv("MG_AUDIO", "test")
	for _, k := range []string{"tts", "stt"} {
		v := s.Providers[k]
		v.Model = "mock"
		v.URL = mock.URL + "/" + v.Kind
		s.Providers[k] = v
	}
	p := s.Providers["gateway"]
	p.Model = "mock"
	p.URL = mock.URL
	p.Input = 10
	p.Output = 20
	s.Providers["gateway"] = p
	p.URL += "/limited"
	s.Providers["limited"] = p
	p.URL = mock.URL + "/bad"
	s.Providers["bad"] = p
	a := s.Apps["demo"]
	a.KeyEnv = "OTHER_CALL"
	a.FinanceEnv = "OTHER_FIN"
	s.Apps["other"] = a
	a.Features["explain"].Routes["assistant"] = []string{"limited", "gateway"}
	a.Features["explain"].Routes["bad"] = []string{"bad"}
	t.Setenv("MG_AUDIT", strings.Repeat("audit", 8))
	g := s.router()
	do := func(path, id, f, body string, want int) map[string]any {
		method := "POST"
		if strings.HasPrefix(path, "tasks/") || path == "wallet" {
			method = "GET"
		}
		key := "MG_CALL"
		switch path {
		case "wallet", "grants", "refunds", "reversals":
			key = "MG_FINANCE"
		}
		if f == "other" {
			key = "OTHER_FIN"
		}
		req := httptest.NewRequest(method, "/v1/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+os.Getenv(key))
		req.Header.Set("X-External-User-Id", "U1")
		req.Header.Set("X-Feature-Code", f)
		req.Header.Set("Idempotency-Key", id)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s %s got %d %s", path, id, w.Code, w.Body.String())
		}
		var out map[string]any
		check(json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	balance := func(n float64) {
		t.Helper()
		if got := do("wallet", "", "", "", 200)["balance"]; got != n {
			t.Fatalf("balance %v want %v", got, n)
		}
	}
	const call = "chat/completions"
	const msg = `{"model":"assistant","messages":[{"role":"user","content":"private"}]}`
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); do("grants", "gift", "", `{"amount":300}`, 200) }()
	}
	wg.Wait()
	balance(300)
	if do("wallet", "", "other", "", 200)["balance"] != float64(0) {
		t.Fatal("cross app")
	}
	do("grants", "gift", "", `{"amount":310}`, 409)
	do(call, "c1", "explain", msg, 200)
	do(call, "c1", "explain", msg, 200)
	do(call, "c2", "practice", msg, 200)
	spool = t.TempDir()
	do("audio/speech", "c3", "speech", `{"model":"voice","voice":"narrator","input":"hello"}`, 202)
	wait := func(id string) map[string]any {
		for i := 0; i < 100; i++ {
			v := do("tasks/"+id, "", "", "", 200)
			if v["state"] != "sent" {
				return v
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("task timeout")
		return nil
	}
	if wait("c3")["asset_id"] != "c3" {
		t.Fatal("tts")
	}

	do("orders", "order", "feedback", "{}", 200)
	wav := make([]byte, 32044)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	copy(wav[36:], "data")
	for i, v := range map[int]uint32{4: 32036, 16: 16, 20: 65537, 24: 16000, 28: 32000, 32: 1048578, 40: 32000} {
		binary.LittleEndian.PutUint32(wav[i:], v)
	}
	asset := do("assets", "upload", "", string(encoded(map[string]any{"wav_base64": wav})), 200)
	do("audio/transcriptions", "listen", "feedback", fmt.Sprintf(`{"model":"listen","order_id":"order","asset_id":"%s"}`, asset["asset_id"]), 202)
	if wait("listen")["text"] != "mock transcript" {
		t.Fatal("stt")
	}
	do("orders/finish", "early", "feedback", `{"order_id":"order","delivered":true}`, 409)
	do(call, "child", "feedback", `{"order_id":"order",`+msg[1:], 200)
	do("orders/finish", "delivery", "feedback", `{"order_id":"order","delivered":true}`, 200)
	balance(273)
	do(call, "invalid-json", "explain", `{"response_format":{"type":"json_object"},`+msg[1:], 502)
	balance(273)
	do(call, "fail", "explain", strings.Replace(msg, "assistant", "bad", 1), 502)
	balance(273)
	do(call, "meter", "meter", msg, 200)
	balance(272)
	do("grants", "extra", "", `{"amount":5}`, 200)
	do("reversals", "reverse", "", `{"reference":"extra"}`, 200)
	balance(272)
	do("orders", "held", "feedback", "{}", 200)
	exec("update grants set expires=now()-interval '1 day'")
	do("refunds", "refund", "", `{"reference":"c1"}`, 200)
	do("orders/finish", "cancel", "feedback", `{"order_id":"held","delivered":false}`, 200)
	balance(0)
	do(call, "overdraft", "explain", msg, 402)

	do("grants", "last", "", `{"amount":8}`, 200)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/orders", strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+os.Getenv("MG_CALL"))
			req.Header.Set("X-Feature-Code", "feedback")
			req.Header.Set("X-External-User-Id", "U1")
			req.Header.Set("Idempotency-Key", fmt.Sprintf("race-%d", i))
			g.ServeHTTP(w, req)
			if w.Code != 200 && w.Code != 402 {
				t.Error(w.Code)
			}
		}(i)
	}
	wg.Wait()
	balance(0)
	var count int
	check(pool.QueryRow(ctx, "select count(*) from operations where id like 'race-%'").Scan(&count))
	if count != 1 {
		t.Fatal("overdraft")
	}
	exec("update operations set state='sent' where id='fail'")
	exec(recoverSQL)
	check(pool.QueryRow(ctx, "select count(*) from operations where id='fail' and state='review'").Scan(&count))
	if count != 1 {
		t.Fatal("recovery")
	}
	req := httptest.NewRequest("GET", "/internal/attempts?app=demo&id=c1", nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("MG_AUDIT"))
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	var logRows []map[string]any
	check(json.Unmarshal(w.Body.Bytes(), &logRows))
	if len(logRows) != 2 || strings.Contains(w.Body.String(), "private") || logRows[0]["cost"] != "2" {
		t.Fatalf("audit %s", w.Body.String())
	}
}
