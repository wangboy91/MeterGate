package main

import (
	"bytes"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"strings"
)

// Normalize the supported text protocols to the public Chat Completions
// contract. Rich tool calls and streams require separate adapters.
func (r *request) sendOtherText(p Provider) result {
	var system []string
	var messages []gin.H
	for _, item := range r.body["messages"].([]any) {
		m, ok := item.(map[string]any)
		if !ok || !has([]string{"system", "user", "assistant"}, str(m["role"])) {
			return result{status: 400}
		}
		content, ok := m["content"].(string)
		if !ok {
			return result{status: 400}
		}
		if str(m["role"]) == "system" {
			system = append(system, content)
		} else {
			messages = append(messages, gin.H{"role": str(m["role"]), "content": content})
		}
	}
	max := int64(1024)
	if v, ok := r.body["max_tokens"]; ok {
		max = integer(v)
		if max == 0 {
			return result{status: 400}
		}
	}
	format, hasFormat := r.body["response_format"].(map[string]any)
	var payload gin.H
	switch p.Protocol {
	case "openai-responses":
		payload = gin.H{"model": p.Model, "input": messages, "max_output_tokens": max}
		if len(system) > 0 {
			payload["instructions"] = strings.Join(system, "\n")
		}
		if hasFormat {
			mode := str(format["type"])
			switch mode {
			case "text", "json_object":
				payload["text"] = gin.H{"format": format}
			case "json_schema":
				f, ok := format["json_schema"].(map[string]any)
				if !ok {
					return result{status: 400}
				}
				out := gin.H{"type": "json_schema"}
				for k, v := range f {
					out[k] = v
				}
				payload["text"] = gin.H{"format": out}
			default:
				return result{status: 400}
			}
		}
	case "anthropic":
		if hasFormat && str(format["type"]) != "text" {
			return result{status: 400}
		}
		payload = gin.H{"model": p.Model, "messages": messages, "max_tokens": max}
		if len(system) > 0 {
			payload["system"] = strings.Join(system, "\n")
		}
	case "gemini":
		var contents []gin.H
		for _, m := range messages {
			role := m["role"]
			if role == "assistant" {
				role = "model"
			}
			contents = append(contents, gin.H{"role": role, "parts": []gin.H{{"text": m["content"]}}})
		}
		generation := gin.H{"maxOutputTokens": max}
		if v, ok := r.body["temperature"]; ok {
			generation["temperature"] = v
		}
		if hasFormat {
			switch str(format["type"]) {
			case "text":
			case "json_object":
				generation["responseMimeType"] = "application/json"
			case "json_schema":
				schema, ok := format["json_schema"].(map[string]any)
				if !ok || schema["schema"] == nil {
					return result{status: 400}
				}
				generation["responseMimeType"] = "application/json"
				generation["responseJsonSchema"] = schema["schema"]
			default:
				return result{status: 400}
			}
		}
		payload = gin.H{"contents": contents, "generationConfig": generation}
		if len(system) > 0 {
			payload["systemInstruction"] = gin.H{"parts": []gin.H{{"text": strings.Join(system, "\n")}}}
		}
	default:
		return result{status: 400}
	}
	if p.Protocol != "gemini" {
		if v, ok := r.body["temperature"]; ok {
			payload["temperature"] = v
		}
	}
	req, e := http.NewRequestWithContext(r.c.Request.Context(), "POST", p.URL, bytes.NewReader(encoded(payload)))
	check(e)
	req.Header.Set("Content-Type", "application/json")
	switch p.Protocol {
	case "anthropic":
		req.Header.Set("x-api-key", p.secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		req.Header.Set("x-goog-api-key", p.secret)
	default:
		req.Header.Set("Authorization", "Bearer "+p.secret)
	}
	resp, e := r.client.Do(req)
	if e != nil {
		return result{}
	}
	defer resp.Body.Close()
	out := result{status: resp.StatusCode}
	if out.status != 200 {
		return out
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if e != nil || len(raw) > 2<<20 {
		return out
	}
	type segment struct{ Type, Text string }
	type usage struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
	}
	var v struct {
		Output        []struct{ Content []segment }
		Content       []segment
		Usage         *usage
		Candidates    []struct{ Content struct{ Parts []segment } }
		UsageMetadata *struct {
			Prompt   *int64 `json:"promptTokenCount"`
			Output   *int64 `json:"candidatesTokenCount"`
			Thoughts int64  `json:"thoughtsTokenCount"`
		}
	}
	if json.Unmarshal(raw, &v) != nil {
		return out
	}
	var parts []segment
	var in, output *int64
	if v.Usage != nil {
		in, output = v.Usage.Input, v.Usage.Output
	}
	switch p.Protocol {
	case "openai-responses":
		for _, item := range v.Output {
			parts = append(parts, item.Content...)
		}
	case "anthropic":
		parts = v.Content
	case "gemini":
		if len(v.Candidates) > 0 {
			parts = v.Candidates[0].Content.Parts
		}
		if v.UsageMetadata != nil {
			in, output = v.UsageMetadata.Prompt, v.UsageMetadata.Output
			if output != nil {
				n := *output + v.UsageMetadata.Thoughts
				output = &n
			}
		}
	}
	if in != nil && output != nil && *in >= 0 && *output >= 0 && *in <= 1e9 && *output <= 1e9 {
		out.input, out.output, out.known = *in, *output, true
	}
	var content strings.Builder
	for _, part := range parts {
		if part.Type == "" || part.Type == "text" || part.Type == "output_text" {
			content.WriteString(part.Text)
		}
	}
	text := content.String()
	if text == "" || (hasFormat && str(format["type"]) != "text" && !json.Valid([]byte(text))) {
		return out
	}
	out.body = gin.H{"id": r.id, "object": "chat.completion", "model": r.body["model"], "choices": []gin.H{{"index": 0, "message": gin.H{"role": "assistant", "content": text}, "finish_reason": "stop"}}}
	if out.known {
		out.body["usage"] = gin.H{"prompt_tokens": out.input, "completion_tokens": out.output, "total_tokens": out.input + out.output}
	}
	return out
}
