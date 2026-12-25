package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Rich agent payloads must stay on a protocol that preserves tool IDs,
// argument deltas and provider-specific reasoning fields.
func (r *request) prepareText() {
	b := r.body
	var input any
	limit := "max_tokens"
	var allowed string
	switch r.c.FullPath() {
	case "/v1/responses":
		r.protocol = "openai-responses"
		input = b["input"]
		limit = "max_output_tokens"
		allowed = "input instructions tools tool_choice parallel_tool_calls reasoning include text store truncation top_p max_output_tokens metadata"
		b["store"] = false
		for _, v := range list(input) {
			require(str(obj(v)["type"]) != "item_reference", 400, "history_required")
		}
	case "/v1/messages":
		r.protocol = "anthropic"
		input = b["messages"]
		allowed = "messages system tools tool_choice max_tokens top_p top_k stop_sequences thinking cache_control output_config"
	case "/v1beta/models/:action", "/v1/models/:action":
		r.protocol = "gemini"
		alias, method, ok := strings.Cut(r.c.Param("action"), ":")
		require(ok && has([]string{"generateContent", "streamGenerateContent"}, method), 400, "invalid_action")
		b["model"], b["stream"] = alias, method == "streamGenerateContent"
		input = b["contents"]
		allowed = "contents tools toolConfig systemInstruction generationConfig safetySettings"
		limit = "maxOutputTokens"
	default:
		input = b["messages"]
		allowed = "messages response_format tools tool_choice parallel_tool_calls max_tokens max_completion_tokens stream_options top_p stop frequency_penalty presence_penalty seed reasoning_effort"
		if _, ok := b["max_completion_tokens"]; ok {
			_, other := b["max_tokens"]
			require(!other, 400, "conflicting_limits")
			limit = "max_completion_tokens"
		}
		for _, msg := range list(input) {
			m := obj(msg)
			if m["role"] == "tool" || m["tool_calls"] != nil || list(m["content"]) != nil {
				r.protocol = "openai-chat"
			}
		}
		for _, field := range []string{"tools", "tool_choice", "parallel_tool_calls", "max_completion_tokens", "top_p", "stop", "frequency_penalty", "presence_penalty", "seed", "reasoning_effort"} {
			if _, ok := b[field]; ok {
				r.protocol = "openai-chat"
			}
		}
	}
	require(len(list(input)) > 0 || r.protocol == "openai-responses" && str(input) != "", 400, "missing_messages")
	fields := strings.Fields(allowed + " model stream temperature session_id prompt_cache_key")
	for k := range b {
		require(has(fields, k), 400, "unsupported_field")
	}
	if v, ok := b["stream"]; ok {
		_, ok = v.(bool)
		require(ok, 400, "invalid_stream")
	}
	if tools, ok := b["tools"]; ok {
		require(list(tools) != nil, 400, "invalid_tools")
		for _, v := range list(tools) {
			t := obj(v)
			switch r.protocol {
			case "anthropic":
				require(t != nil && (t["type"] == nil || t["type"] == "custom") && t["name"] != nil, 400, "client_tools_only")
			case "gemini":
				require(len(t) == 1 && t["functionDeclarations"] != nil, 400, "client_tools_only")
			default:
				require(t["type"] == "function" || r.protocol == "openai-responses" && t["type"] == "custom", 400, "client_tools_only")
			}
		}
	}
	config := b
	if r.protocol == "gemini" {
		config = obj(b["generationConfig"])
		if config == nil {
			config = map[string]any{}
			b["generationConfig"] = config
		}
		if n, ok := config["candidateCount"]; ok {
			require(integer(n) == 1, 400, "single_candidate_only")
		}
	}
	maxOut := int64(1024)
	if n, ok := config[limit]; ok {
		maxOut = integer(n)
		require(maxOut > 0, 400, "invalid_limit")
	} else if r.caller.DailyTokens > 0 || r.protocol == "anthropic" {
		config[limit] = json.Number("1024")
	}
	r.reserveTokens = int64(len(encoded(b))) + maxOut
}

func (r *request) agentRequest(p Provider) *http.Request {
	body := gin.H{}
	for k, v := range r.body {
		if !has([]string{"session_id", "prompt_cache_key"}, k) {
			body[k] = v
		}
	}
	body["model"] = p.Model
	endpoint := p.URL
	stream := body["stream"] == true
	if p.Protocol == "gemini" {
		delete(body, "model")
		delete(body, "stream")
		if stream {
			endpoint = strings.Replace(endpoint, ":generateContent", ":streamGenerateContent", 1) + "?alt=sse"
		}
	} else if p.Protocol == "openai-chat" && stream {
		body["stream_options"] = gin.H{"include_usage": true}
	}
	session := r.cacheHints(p, body)
	req, err := http.NewRequestWithContext(r.c.Request.Context(), "POST", endpoint, bytes.NewReader(encoded(body)))
	check(err)
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	setSession(req, session)
	switch p.Protocol {
	case "anthropic":
		req.Header.Set("x-api-key", p.secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		req.Header.Set("x-goog-api-key", p.secret)
	default:
		req.Header.Set("Authorization", "Bearer "+p.secret)
	}
	return req
}

func parseEvent(raw []byte) map[string]any {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF {
		return nil
	}
	return m
}

func (u streamUsage) apply(res *result) {
	if u.known() {
		res.input, res.output, res.cached, res.written, res.known = u.input, u.output, u.cached, u.written, true
	}
}

func (r *request) sendAgent(p Provider) result {
	stream := r.body["stream"] == true
	client := *r.client
	if stream {
		client.Timeout = 5 * time.Minute
	}
	resp, e := client.Do(r.agentRequest(p))
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	res := result{status: resp.StatusCode}
	if res.status != 200 {
		return res
	}
	var usage streamUsage
	var seen, terminal, failed bool
	var preview strings.Builder
	consume := func(raw []byte) bool {
		m := parseEvent(raw)
		if m == nil || m["error"] != nil {
			failed = true
			return false
		}
		typ := str(m["type"])
		if typ == "error" || typ == "response.failed" || typ == "response.incomplete" && obj(m["response"])["error"] != nil {
			failed = true
			return false
		}
		if _, ok := m["model"]; ok {
			m["model"] = r.body["model"]
		}
		switch p.Protocol {
		case "openai-chat":
			usage.read(p.Protocol, obj(m["usage"]))
			for _, v := range list(m["choices"]) {
				choice := obj(v)
				msg := obj(choice["message"])
				if stream {
					msg = obj(choice["delta"])
				}
				if str(msg["content"]) != "" || len(list(msg["tool_calls"])) > 0 || str(msg["refusal"]) != "" {
					seen = true
				}
			}
		case "openai-responses":
			response := m
			if stream {
				response = obj(m["response"])
			}
			if response != nil {
				response["model"] = r.body["model"]
				usage.read(p.Protocol, obj(response["usage"]))
				if len(list(response["output"])) > 0 {
					seen = true
				}
			}
			if typ == "response.output_text.delta" || typ == "response.function_call_arguments.delta" {
				seen = true
			}
			terminal = typ == "response.completed" || typ == "response.incomplete"
		case "anthropic":
			if msg := obj(m["message"]); msg != nil {
				msg["model"] = r.body["model"]
				usage.read(p.Protocol, obj(msg["usage"]))
			}
			usage.read(p.Protocol, obj(m["usage"]))
			if len(list(m["content"])) > 0 || typ == "content_block_delta" || typ == "content_block_start" && obj(m["content_block"])["type"] == "tool_use" {
				seen = true
			}
			terminal = typ == "message_stop"
		case "gemini":
			usage.read(p.Protocol, obj(m["usageMetadata"]))
			if m["modelVersion"] != nil {
				m["modelVersion"] = r.body["model"]
			}
			for _, v := range list(m["candidates"]) {
				c := obj(v)
				if len(list(obj(c["content"])["parts"])) > 0 {
					seen = true
				}
				if str(c["finishReason"]) != "" {
					terminal = true
				}
			}
		}
		if seen {
			r.firstToken()
		}
		if !stream {
			if seen {
				res.body = gin.H(m)
			}
			return false
		}
		if preview.Len() < 8192 {
			if data := encoded(redactLog(m)); len(data) <= 8192-preview.Len() {
				preview.Write(data)
				preview.WriteByte('\n')
			}
		}
		event := ""
		if p.Protocol == "anthropic" || p.Protocol == "openai-responses" {
			if !valid.MatchString(typ) {
				failed = true
				return false
			}
			event = "event: " + typ + "\n"
		}
		if terminal {
			res.terminal = event + "data: " + string(encoded(m)) + "\n\n"
			return false
		}
		r.streamHeaders()
		if _, err := fmt.Fprintf(r.c.Writer, "%sdata: %s\n\n", event, encoded(m)); err != nil {
			failed = true
			return false
		}
		r.c.Writer.Flush()
		return true
	}
	if !stream {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
		if err == nil && len(raw) <= 2<<20 {
			consume(raw)
		}
	} else if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		err := readSSE(resp.Body, func(data string) bool {
			if data == "[DONE]" && p.Protocol == "openai-chat" {
				terminal = true
				res.terminal = "data: [DONE]\n\n"
				return false
			}
			return consume([]byte(data))
		})
		if err == nil && terminal && seen && !failed {
			res.body = gin.H{"events": preview.String()}
		} else if r.c.Writer.Written() {
			fmt.Fprint(r.c.Writer, "event: error\ndata: {\"error\":{\"message\":\"stream_incomplete\"}}\n\n")
		}
	}
	usage.apply(&res)
	return res
}

func (r *request) streamHeaders() {
	if !r.c.Writer.Written() {
		r.c.Header("Content-Type", "text/event-stream")
		r.c.Header("X-Accel-Buffering", "no")
		r.c.Header("Cache-Control", "no-store")
		r.c.Status(200)
	}
}
