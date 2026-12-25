package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentSSE(t *testing.T) {
	cases := []struct {
		protocol, path, auth, upAuth, body, events, terminal string
	}{
		{"openai-chat", "/v1/chat/completions", "Authorization", "Authorization", `{"model":"public","stream":true,"messages":[{"role":"user","content":"test"}],"tools":[{"type":"function","function":{"name":"lookup"}}]}`,
			`data: {"model":"private","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"lookup","arguments":"{}"}}]}}]}

data: {"choices":[],"usage":{"prompt_tokens":20,"prompt_cache_hit_tokens":10,"completion_tokens":5}}

data: [DONE]

`, "[DONE]"},
		{"openai-responses", "/v1/responses", "Authorization", "Authorization", `{"model":"public","stream":true,"input":[{"type":"function_call_output","call_id":"c","output":"ok"}],"tools":[{"type":"function","name":"lookup"}]}`,
			`data: {"type":"response.function_call_arguments.delta","delta":"lookup"}

data: {"type":"response.completed","response":{"model":"private","usage":{"input_tokens":20,"input_tokens_details":{"cached_tokens":10},"output_tokens":5}}}

`, "event: response.completed"},
		{"anthropic", "/v1/messages", "x-api-key", "x-api-key", `{"model":"public","stream":true,"messages":[{"role":"user","content":"go"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`,
			`data: {"type":"message_start","message":{"model":"private","usage":{"input_tokens":6,"cache_creation_input_tokens":4,"cache_read_input_tokens":10,"output_tokens":0}}}

data: {"type":"content_block_start","content_block":{"type":"tool_use","name":"lookup"}}

data: {"type":"message_delta","usage":{"output_tokens":5}}

data: {"type":"message_stop"}

`, "event: message_stop"},
		{"gemini", "/v1beta/models/public:streamGenerateContent?alt=sse", "x-goog-api-key", "x-goog-api-key", `{"contents":[{"role":"user","parts":[{"text":"go"}]}],"tools":[{"functionDeclarations":[{"name":"lookup"}]}]}`,
			`data: {"modelVersion":"private","candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":20,"cachedContentTokenCount":10,"candidatesTokenCount":5}}

`, "functionCall"},
	}
	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			t.Setenv("MG_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
			t.Setenv("UP_TEST", "supplier-secret")
			mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, err := io.ReadAll(r.Body)
				check(err)
				if !strings.Contains(string(data), "lookup") || strings.Contains(string(data), "public") || !strings.HasSuffix(r.Header.Get(tc.upAuth), "supplier-secret") {
					t.Error("upstream contract")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tc.events)
			}))
			defer mock.Close()
			p := Provider{Supplier: "mock", Model: "private", Protocol: tc.protocol, Kind: "chat", Lane: "paid", Cap: 1000, Path: "/models/{model}:generateContent", Input: 1000, Output: 1000}
			x := newAccessFixture(t, map[string]Provider{"a": p, "b": p}, map[string]Supplier{"mock": {Name: "mock", BaseURL: mock.URL, KeyEnv: "UP_TEST"}}, mock.Client())
			_, key, _ := x.issue("agent")
			if tc.auth == "Authorization" {
				key = "Bearer " + key
			}
			res := x.do("POST", tc.path, "", "tool", "session", parseEvent([]byte(tc.body)), 200, tc.auth, key)
			sse := str(res["sse"])
			if !strings.Contains(sse, tc.terminal) || !strings.Contains(sse, "lookup") || strings.Contains(sse, "private") {
				t.Fatalf("stream %s", sse)
			}
			var in, out, cached, write int
			var state string
			check(x.s.pool.QueryRow(context.Background(), "select state,input_units,output_units,cached_units,cache_write from requests join attempts using(app,id) where id='tool'").Scan(&state, &in, &out, &cached, &write))
			if state != "succeeded" || in != 20 || out != 5 || cached != 10 || tc.protocol == "anthropic" && write != 4 {
				t.Fatalf("execution %s %d %d %d %d", state, in, out, cached, write)
			}
		})
	}
}

func TestScopedFallbackAndConcurrency(t *testing.T) {
	t.Setenv("MG_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("PASS_TEST", "pass-secret")
	t.Setenv("CASH_TEST", "paid-secret")
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pass" {
			w.WriteHeader(429)
			return
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":30,"prompt_cache_hit_tokens":20,"completion_tokens":1}}`)
	}))
	defer mock.Close()
	p := Provider{Supplier: "pass", Model: "sub", Kind: "chat", Lane: "pass", Cap: 1000, Path: "/pass"}
	paid := Provider{Supplier: "cash", Model: "paid", Kind: "chat", Lane: "paid", Cap: 1000, Path: "/cash", Input: 1000}
	x := newAccessFixture(t, map[string]Provider{"a": p, "b": paid}, map[string]Supplier{"pass": {Name: "mock", BaseURL: mock.URL, KeyEnv: "PASS_TEST"}, "cash": {Name: "mock", BaseURL: mock.URL, KeyEnv: "CASH_TEST"}}, mock.Client())
	x.save("PUT", "features/explain", featureInput{Name: "Test", Lane: "pass", FallbackLanes: []string{"paid"}, Daily: 1000000, Limit: 3})
	policy, key, id := x.issue("agent")
	policy.Lanes = []string{"pass"}
	x.save("PUT", "keys/"+id, policy)
	const path = "/v1/chat/completions"
	body := map[string]any{"model": "public", "messages": []any{map[string]any{"role": "user", "content": "ok"}}}
	x.do("POST", path, key, "blocked", "", body, 502)
	policy.Lanes = append(policy.Lanes, "paid")
	x.save("PUT", "keys/"+id, policy)
	x.s.cooldown.Delete("a")
	done := make(chan struct{})
	go func() { defer close(done); x.do("POST", path, key, "accepted", "", body, 200) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("paid fallback unavailable")
	}
	x.do("POST", path, key, "busy", "", body, 429)
	close(release)
	<-done
	logs := x.do("GET", "/admin/apps/test/requests/accepted", "", "", "", nil, 200)
	if len(list(logs["attempts"])) != 2 {
		t.Fatal("missing attempt")
	}
}
