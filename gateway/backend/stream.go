package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"strings"
	"time"
)

type streamUsage struct {
	input, output, cached, written int64
	hasIn, hasOut                  bool
}

func numeric(m map[string]any, key string) (int64, bool) {
	v, ok := m[key].(json.Number)
	if !ok {
		return 0, false
	}
	n, e := v.Int64()
	return n, e == nil && n >= 0 && n <= 1e9
}
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func list(v any) []any         { v2, _ := v.([]any); return v2 }
func (u *streamUsage) read(protocol string, m map[string]any) {
	if m == nil {
		return
	}
	inKey, outKey := "input_tokens", "output_tokens"
	if protocol == "openai-chat" {
		inKey, outKey = "prompt_tokens", "completion_tokens"
	}
	if protocol == "gemini" {
		inKey, outKey = "promptTokenCount", "candidatesTokenCount"
	}
	if n, ok := numeric(m, inKey); ok {
		u.input, u.hasIn = n, true
		switch protocol {
		case "openai-chat":
			u.cached, _ = numeric(obj(m["prompt_tokens_details"]), "cached_tokens")
			if write, ok := numeric(obj(m["prompt_tokens_details"]), "cache_write_tokens"); ok {
				u.written = write
			}
			if hits, ok := numeric(m, "prompt_cache_hit_tokens"); ok {
				u.cached = hits
			}
		case "openai-responses":
			u.cached, _ = numeric(obj(m["input_tokens_details"]), "cached_tokens")
		case "anthropic":
			cache, _ := numeric(m, "cache_read_input_tokens")
			creation, _ := numeric(m, "cache_creation_input_tokens")
			u.cached = cache
			u.written = creation
			u.input += cache + creation
		case "gemini":
			u.cached, _ = numeric(m, "cachedContentTokenCount")
		}
	}
	if n, ok := numeric(m, outKey); ok {
		if protocol == "gemini" {
			thoughts, _ := numeric(m, "thoughtsTokenCount")
			n += thoughts
		}
		u.output, u.hasOut = n, true
	}
}
func (u streamUsage) known() bool {
	return u.hasIn && u.hasOut && u.input <= 1e9 && u.output <= 1e9 && u.cached+u.written <= u.input
}
func readSSE(reader io.Reader, consume func(string) bool) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var event strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if event.Len() > 0 {
				data := strings.TrimSuffix(event.String(), "\n")
				event.Reset()
				if !consume(data) {
					return nil
				}
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if event.Len()+len(line) > 1<<20 {
				return fmt.Errorf("event too large")
			}
			event.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			event.WriteByte('\n')
		}
	}
	if event.Len() > 0 {
		consume(strings.TrimSuffix(event.String(), "\n"))
	}
	return scanner.Err()
}
func (r *request) streamRequest(p Provider) *http.Request {
	if p.Protocol != "openai-chat" {
		return r.otherTextRequest(p, true)
	}
	payload := gin.H{"model": p.Model, "messages": r.body["messages"], "stream": true, "stream_options": gin.H{"include_usage": true}}
	for _, k := range []string{"temperature", "max_tokens", "response_format"} {
		if v, ok := r.body[k]; ok {
			payload[k] = v
		}
	}
	session := r.cacheHints(p, payload)
	req, e := http.NewRequestWithContext(r.c.Request.Context(), "POST", p.URL, bytes.NewReader(encoded(payload)))
	check(e)
	setSession(req, session)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.secret)
	return req
}
func (r *request) sendStream(p Provider) result {
	req := r.streamRequest(p)
	if req == nil {
		return result{status: 400}
	}
	req.Header.Set("Accept", "text/event-stream")
	client := *r.client
	client.Timeout = 5 * time.Minute
	response, e := client.Do(req)
	if e != nil {
		return result{}
	}
	defer response.Body.Close()
	result := result{status: response.StatusCode}
	if result.status != 200 {
		return result
	}
	if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		return result
	}
	var usage streamUsage
	var terminal, failed, seen, writeFailed bool
	var reason = "stop"
	var preview strings.Builder
	var structured strings.Builder
	format := obj(r.body["response_format"])
	strict := format != nil && str(format["type"]) != "text"
	write := func(data any) bool {
		if !r.c.Writer.Written() {
			r.c.Header("Content-Type", "text/event-stream")
			r.c.Header("X-Accel-Buffering", "no")
			r.c.Header("Cache-Control", "no-store")
			r.c.Status(200)
		}
		if _, e := fmt.Fprintf(r.c.Writer, "data: %s\n\n", encoded(data)); e != nil {
			writeFailed = true
			return false
		}
		r.c.Writer.Flush()
		return true
	}
	chunk := func(delta gin.H, finish any) bool {
		return write(gin.H{"id": r.id, "object": "chat.completion.chunk", "model": r.body["model"], "choices": []gin.H{{"index": 0, "delta": delta, "finish_reason": finish}}})
	}
	emit := func(text string) bool {
		if text == "" {
			return true
		}
		if !seen {
			seen = true
			r.firstToken()
			if !chunk(gin.H{"role": "assistant"}, nil) {
				return false
			}
		}
		if preview.Len() < 8192 {
			limit := min(len(text), 8192-preview.Len())
			preview.WriteString(text[:limit])
		}
		if strict {
			if structured.Len()+len(text) > 1<<20 {
				failed = true
				return false
			}
			structured.WriteString(text)
		}
		return chunk(gin.H{"content": text}, nil)
	}
	e = readSSE(response.Body, func(data string) bool {
		if data == "[DONE]" {
			if p.Protocol == "openai-chat" {
				terminal = true
			}
			return false
		}
		var m map[string]any
		decoder := json.NewDecoder(strings.NewReader(data))
		decoder.UseNumber()
		if decoder.Decode(&m) != nil {
			failed = true
			return false
		}
		if m["error"] != nil {
			failed = true
			return false
		}
		switch p.Protocol {
		case "openai-chat":
			usage.read(p.Protocol, obj(m["usage"]))
			for _, v := range list(m["choices"]) {
				choice := obj(v)
				if f := str(choice["finish_reason"]); f != "" {
					reason = f
				}
				if !emit(str(obj(choice["delta"])["content"])) {
					return false
				}
			}
		case "openai-responses":
			switch str(m["type"]) {
			case "response.output_text.delta":
				return emit(str(m["delta"]))
			case "response.completed", "response.incomplete":
				usage.read(p.Protocol, obj(obj(m["response"])["usage"]))
				terminal = true
				if str(m["type"]) == "response.incomplete" {
					reason = "length"
				}
				return false
			case "response.failed", "error":
				failed = true
				return false
			}
		case "anthropic":
			switch str(m["type"]) {
			case "message_start":
				usage.read(p.Protocol, obj(obj(m["message"])["usage"]))
			case "content_block_start":
				if !emit(str(obj(m["content_block"])["text"])) {
					return false
				}
			case "content_block_delta":
				return emit(str(obj(m["delta"])["text"]))
			case "message_delta":
				usage.read(p.Protocol, obj(m["usage"]))
				if str(obj(m["delta"])["stop_reason"]) == "max_tokens" {
					reason = "length"
				}
			case "message_stop":
				terminal = true
				return false
			case "error":
				failed = true
				return false
			}
		case "gemini":
			usage.read(p.Protocol, obj(m["usageMetadata"]))
			for _, v := range list(m["candidates"]) {
				candidate := obj(v)
				for _, part := range list(obj(candidate["content"])["parts"]) {
					if obj(part)["thought"] == true {
						continue
					}
					if !emit(str(obj(part)["text"])) {
						return false
					}
				}
				if stop := str(candidate["finishReason"]); stop != "" {
					terminal = true
					if stop == "MAX_TOKENS" {
						reason = "length"
					} else if stop != "STOP" {
						failed = true
					}
				}
			}
		}
		return !writeFailed && !failed
	})
	usage.apply(&result)
	if e != nil || writeFailed || failed || !terminal || !seen || (strict && !json.Valid([]byte(structured.String()))) {
		if r.c.Writer.Written() && !writeFailed {
			write(gin.H{"error": gin.H{"message": "流式调用未完整结束", "code": "stream_incomplete"}})
		}
		return result
	}
	if !chunk(gin.H{}, reason) {
		return result
	}
	if result.known {
		write(gin.H{"id": r.id, "object": "chat.completion.chunk", "model": r.body["model"], "choices": []any{}, "usage": gin.H{"prompt_tokens": result.input, "completion_tokens": result.output, "total_tokens": result.input + result.output, "prompt_tokens_details": gin.H{"cached_tokens": result.cached, "cache_write_tokens": result.written}}})
	}

	result.body = gin.H{"id": r.id, "choices": []gin.H{{"message": gin.H{"role": "assistant", "content": preview.String()}, "finish_reason": reason}}}
	return result
}

func (r *request) finishStream() {
	fmt.Fprint(r.c.Writer, "data: [DONE]\n\n")
	r.c.Writer.Flush()
}
