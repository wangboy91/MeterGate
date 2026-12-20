package main

import (
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizedStreams(t *testing.T) {
	cases := []struct{ protocol, events string }{
		{"openai-responses", `data: {"type":"response.output_text.delta","delta":"hello"}

data: {"type":"response.completed","response":{"usage":{"input_tokens":10,"output_tokens":4}}}

`},
		{"anthropic", `data: {"type":"message_start","message":{"usage":{"input_tokens":8,"cache_read_input_tokens":2,"output_tokens":0}}}

data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}

data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}

data: {"type":"message_stop"}

`},
		{"gemini", `data: {"candidates":[{"content":{"parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3,"thoughtsTokenCount":1}}

`},
	}
	for _, tc := range cases {
		t.Run(tc.protocol, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if tc.protocol == "gemini" && !strings.Contains(req.URL.String(), ":streamGenerateContent?alt=sse") {
					t.Fatal(req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.events)), Header: http.Header{"Content-Type": []string{"text/event-stream"}}}, nil
			})}
			r := &request{Server: &Server{client: client}, c: c, id: "stable", body: map[string]any{"model": "alias", "messages": []any{map[string]any{"role": "user", "content": "test"}}}}
			p := Provider{Protocol: tc.protocol, Kind: "chat", URL: "https://example.test/v1/models/x:generateContent", Model: "actual", secret: "mock"}
			res := r.sendStream(p)
			if res.body == nil || !res.known || res.input != 10 || res.output != 4 {
				t.Fatalf("usage %+v", res)
			}
			if strings.Contains(w.Body.String(), "[DONE]") {
				t.Fatal("done before ledger settlement")
			}
			r.finishStream(gin.H{"state": "paid"})
			if !strings.Contains(w.Body.String(), "hello") || !strings.Contains(w.Body.String(), "[DONE]") || !strings.Contains(w.Body.String(), "\"model\":\"alias\"") {
				t.Fatal(w.Body.String())
			}
		})
	}
}
