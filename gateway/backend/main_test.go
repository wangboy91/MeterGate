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
	for _, file := range []string{"../db/001.sql", "../db/002-text-nodes.sql"} {
		ddl, err := os.ReadFile(file)
		check(err)
		exec(string(ddl))
	}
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
	for _, k := range []string{"MG_CALL", "OTHER_CALL"} {
		t.Setenv(k, strings.Repeat(k, 8))
	}
	t.Setenv("MG_UPSTREAM", "test")
	s := Server{pool: pool, client: mock.Client()}
	b, e := os.ReadFile("../config.example.json")
	check(e)
	decodeConfig(b, &s.Config)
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
	s.Apps["other"] = a
	a.Features["explain"].Routes["assistant"] = []string{"limited", "gateway"}
	a.Features["explain"].Routes["bad"] = []string{"bad"}
	t.Setenv("MG_AUDIT", strings.Repeat("audit", 8))
	g := s.router()
	do := func(path, id, f, body string, want int) map[string]any {
		method := "POST"
		if strings.HasPrefix(path, "tasks/") {
			method = "GET"
		}
		key := "MG_CALL"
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
	const call = "chat/completions"
	const msg = `{"model":"assistant","messages":[{"role":"user","content":"private"}]}`
	var wg sync.WaitGroup
	do(call, "c1", "explain", msg, 200)
	do(call, "c1", "explain", msg, 200)
	do(call, "c2", "practice", msg, 200)
	spool = t.TempDir()
	do("audio/speech", "c3", "speech", `{"model":"voice","voice":"narrator","input":"hello"}`, 202)
	wait := func(id string) map[string]any {
		for i := 0; i < 100; i++ {
			v := do("tasks/"+id, "", "", "", 200)
			if v["state"] != "running" {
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

	wav := make([]byte, 32044)
	copy(wav, "RIFF")
	copy(wav[8:], "WAVEfmt ")
	copy(wav[36:], "data")
	for i, v := range map[int]uint32{4: 32036, 16: 16, 20: 65537, 24: 16000, 28: 32000, 32: 1048578, 40: 32000} {
		binary.LittleEndian.PutUint32(wav[i:], v)
	}
	asset := do("assets", "upload", "", string(encoded(map[string]any{"wav_base64": wav})), 200)
	do("audio/transcriptions", "listen", "feedback", fmt.Sprintf(`{"model":"listen","asset_id":"%s"}`, asset["asset_id"]), 202)
	if wait("listen")["text"] != "mock transcript" {
		t.Fatal("stt")
	}
	do(call, "feedback-1", "feedback", msg, 200)
	do(call, "invalid-json", "explain", `{"response_format":{"type":"json_object"},`+msg[1:], 502)
	do(call, "fail", "explain", strings.Replace(msg, "assistant", "bad", 1), 502)
	do(call, "c1", "practice", msg, 409)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(msg))
			req.Header.Set("Authorization", "Bearer "+os.Getenv("MG_CALL"))
			req.Header.Set("X-Feature-Code", "feedback")
			req.Header.Set("X-External-User-Id", "U1")
			req.Header.Set("Idempotency-Key", "race-shared")
			g.ServeHTTP(w, req)
			if w.Code != 200 && w.Code != 429 {
				t.Error(w.Code)
			}
		}()
	}
	wg.Wait()
	var count int
	check(pool.QueryRow(ctx, "select count(*) from requests where id like 'race-%'").Scan(&count))
	if count != 1 {
		t.Fatal("concurrent replay duplicated")
	}
	exec("update requests set state='running' where id='fail'")
	exec(recoverSQL)
	check(pool.QueryRow(ctx, "select count(*) from requests where id='fail' and state='review'").Scan(&count))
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
