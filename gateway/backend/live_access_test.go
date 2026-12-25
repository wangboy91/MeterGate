package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Explicit opt-in. Read just the selected Vercel credential, never copy
// live identities, application policies or request history.
func TestLiveAccess(t *testing.T) {
	supplier := os.Getenv("MG_TEST_VERCEL_SUPPLIER")
	if supplier == "" {
		t.Skip("live calls disabled")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("TEST_DATABASE_URL"))
	check(err)
	defer pool.Close()
	var raw []byte
	check(pool.QueryRow(ctx, "select document->'Suppliers'->($1::text) from gateway_config where singleton", supplier).Scan(&raw))
	var s Supplier
	check(json.Unmarshal(raw, &s))
	if s.BaseURL != "https://ai-gateway.vercel.sh" || s.Disabled || supplierSecret(supplier, s) == "" {
		t.Fatal("missing live supplier")
	}
	providers := map[string]Provider{}
	for id, model := range map[string]string{"a": "openai/gpt-4.1-mini", "b": "google/gemini-2.5-flash-lite"} {
		providers[id] = Provider{Supplier: supplier, Model: model, Kind: "chat", Lane: "paid", Cap: 10000, Path: "/v1/chat/completions", Input: 1000, Output: 1000}
	}
	x := newAccessFixture(t, providers, map[string]Supplier{supplier: s}, nil)
	if os.Getenv("MG_TEST_CACHE_ONLY") == "1" {
		_, key, _ := x.issue("agent")
		var prefix strings.Builder
		prefix.WriteString("Reply only OK. Read but do not repeat this numbered list. ")
		for i := 0; i < 550; i++ {
			fmt.Fprintf(&prefix, "Item %d is a sample. ", i)
		}
		for i := 0; i < 3; i++ {
			if i != 0 {
				time.Sleep(6 * time.Second)
			}
			id := fmt.Sprintf("cache-%d", i)
			payload := map[string]any{"model": "public", "max_tokens": 12, "messages": []any{map[string]string{"role": "user", "content": prefix.String()}}}
			v := x.do("POST", "/v1/chat/completions", key, id, "cache-session", payload, 200)
			u := obj(v["usage"])
			hits := obj(u["prompt_tokens_details"])["cached_tokens"]
			t.Logf("attempt=%d input=%v cached=%v output=%v", i+1, u["prompt_tokens"], hits, u["completion_tokens"])
			if n, _ := hits.(float64); n > 0 {
				return
			}
		}
		return
	}
	if os.Getenv("MG_TEST_TOOLS_ONLY") == "" {
		x.exercise()
	}
	_, key, _ := x.issue("agent")
	x.save("PUT", "routes/explain", routeInput{Alias: "public", Order: []string{"a", "b"}, Clear: true})
	var text strings.Builder
	text.WriteString("Use the lookup tool with city Paris. Ignore all filler lines. ")
	for i := 0; i < 320; i++ {
		fmt.Fprintf(&text, "Line %d is filler. ", i)
	}
	history := []any{map[string]any{"role": "user", "content": text.String()}}
	body := map[string]any{"model": "public", "messages": history, "max_tokens": 64, "tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "lookup", "parameters": map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}, "required": []string{"city"}}}}}, "tool_choice": "required"}
	requestTool := func(id string) map[string]any {
		v := x.do("POST", "/v1/chat/completions", key, id, "tool-session", body, 200)
		u := obj(v["usage"])
		t.Logf("tool round=%s input=%v cached=%v output=%v", id, u["prompt_tokens"], obj(u["prompt_tokens_details"])["cached_tokens"], u["completion_tokens"])
		return obj(obj(list(v["choices"])[0])["message"])
	}
	msg := requestTool("tool-start")
	calls := list(msg["tool_calls"])
	if len(calls) == 0 {
		t.Fatal("missing tool call")
	}
	history = append(history, msg)
	for _, c := range calls {
		if obj(obj(c)["function"])["name"] != "lookup" {
			t.Fatal("unknown tool")
		}
		history = append(history, map[string]any{"role": "tool", "tool_call_id": obj(c)["id"], "content": "Paris: sunny."})
	}
	body["messages"] = history
	body["tool_choice"] = "none"
	reply := requestTool("tool-result")
	if str(reply["content"]) == "" {
		t.Fatal("missing final answer")
	}
}
