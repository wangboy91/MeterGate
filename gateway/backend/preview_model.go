//go:build previewmodel

// Local preview only. The reserved hostname is routed to an ephemeral HTTPS
// server, with its own transport and certificate trust. Normal builds omit it.
package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
)

type previewTransport struct {
	http.RoundTripper
	upstream *httptest.Server
}

func (t previewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "writer.preview.invalid" {
		return t.RoundTripper.RoundTrip(r)
	}
	req := r.Clone(r.Context())
	req.URL.Host = t.upstream.Listener.Addr().String()
	req.Host = req.URL.Host
	return t.upstream.Client().Transport.RoundTrip(req)
}

func init() {
	mock := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Model    string
			Messages []struct{ Content string }
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&v) != nil || v.Model != "pine-copy-v1" || len(v.Messages) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if v.Messages[len(v.Messages)-1].Content == "[simulate:reject]" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Simulated upstream rejection"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "local-copy", "model": v.Model, "object": "chat.completion",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]string{"role": "assistant", "content": "把春天装进一杯青柚冷萃。\n清亮的柚香先到，咖啡的回甘留在最后。这个周末，来松间喝一杯，第二杯半价。"},
			}},
			"usage": map[string]int{"prompt_tokens": 1500, "completion_tokens": 700, "total_tokens": 2200},
		})
	}))
	http.DefaultTransport = previewTransport{http.DefaultTransport, mock}
}
