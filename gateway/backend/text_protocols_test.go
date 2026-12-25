package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestTextProtocolAdapters(t *testing.T) {
	cases := []struct{ protocol, header, reply, field string }{
		{"openai-responses", "Authorization", `{"output":[{"content":[{"type":"output_text","text":"response"}]}],"usage":{"input_tokens":10,"output_tokens":4}}`, "input"},
		{"anthropic", "x-api-key", `{"content":[{"type":"text","text":"response"}],"usage":{"input_tokens":10,"output_tokens":4}}`, "messages"},
		{"gemini", "x-goog-api-key", `{"candidates":[{"content":{"parts":[{"text":"response"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"thoughtsTokenCount":1}}`, "contents"},
	}
	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if !strings.Contains(req.Header.Get(tc.header), "fixture") {
					t.Fatalf("missing %s", tc.header)
				}
				var body map[string]any
				check(json.NewDecoder(req.Body).Decode(&body))
				if body[tc.field] == nil {
					t.Fatalf("missing payload field %s", tc.field)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.reply)), Header: make(http.Header)}, nil
			})}
			r := &request{Server: &Server{client: client}, c: c, id: "test", body: map[string]any{"model": "stable", "messages": []any{map[string]any{"role": "user", "content": "test"}}}}
			res := r.send(Provider{Kind: "chat", Protocol: tc.protocol, Model: "actual", URL: "https://provider.example/v1", secret: "fixture"})
			if !res.known || res.input != 10 || res.output != 4 || res.body["model"] != "stable" || !strings.Contains(string(encoded(res.body)), "response") {
				t.Fatalf("normalized: %+v", res)
			}
		})
	}
}
