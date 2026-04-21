package azureopenai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/provider"
)

func TestBuildUpstreamURL(t *testing.T) {
	tests := []struct {
		baseURL string
		want    string
	}{
		{"https://eastus.openai.azure.com/openai/v1/", "https://eastus.openai.azure.com/openai/v1/chat/completions"},
		{"https://eastus.openai.azure.com/openai/v1", "https://eastus.openai.azure.com/openai/v1/chat/completions"},
	}
	for _, tt := range tests {
		got := BuildUpstreamURL(tt.baseURL, "chat/completions")
		if got != tt.want {
			t.Errorf("BuildUpstreamURL(%q) = %q, want %q", tt.baseURL, got, tt.want)
		}
	}
}

func TestAdapterNonStreamSuccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证请求
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Errorf("path = %s, want suffix /chat/completions", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}

		// 验证 body 中 model 被替换
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		json.Unmarshal(body, &req)
		if req["model"] != "gpt-4o-prod" {
			t.Errorf("upstream model = %v, want gpt-4o-prod", req["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id":      "chatcmpl-123",
			"object":  "chat.completion",
			"choices": []interface{}{},
			"usage": map[string]int{
				"prompt_tokens":     10,
				"completion_tokens": 20,
				"total_tokens":      30,
			},
		})
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-east",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "gpt-4o-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointChatCompletions,
		Body:       []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
		Stream:     false,
		ModelAlias: "gpt-4o",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", result.StatusCode)
	}
	if result.Usage == nil {
		t.Fatal("usage is nil")
	}
	if result.Usage.PromptTokens != 10 {
		t.Errorf("prompt_tokens = %d, want 10", result.Usage.PromptTokens)
	}
}

func TestAdapterRetryAfterOn429(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-east",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "gpt-4o-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointChatCompletions,
		Body:       []byte(`{"model":"gpt-4o","messages":[]}`),
		Stream:     false,
		ModelAlias: "gpt-4o",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", result.StatusCode)
	}
	if result.RetryAfter != 30 {
		t.Errorf("retry-after = %d, want 30", result.RetryAfter)
	}
}

func TestAdapterStreamResponse(t *testing.T) {
	chunks := []string{
		"data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n",
		"data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\" world\"}}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2,\"total_tokens\":7}}\n\n",
		"data: [DONE]\n\n",
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, c := range chunks {
			w.Write([]byte(c))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-east",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "gpt-4o-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointChatCompletions,
		Body:       []byte(`{"model":"gpt-4o","stream":true,"messages":[]}`),
		Stream:     true,
		ModelAlias: "gpt-4o",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", result.StatusCode)
	}
	if !result.Stream {
		t.Error("expected stream=true in result")
	}

	// 用 httptest.ResponseRecorder 模拟写入
	w := httptest.NewRecorder()
	result.StreamReader(w)

	body := w.Body.String()
	if !strings.Contains(body, "Hello") {
		t.Error("stream body missing Hello")
	}
	if !strings.Contains(body, "[DONE]") {
		t.Error("stream body missing [DONE]")
	}

	// 验证 usage 被窥探到
	if result.Usage == nil {
		t.Fatal("stream usage is nil")
	}
	if result.Usage.PromptTokens != 5 {
		t.Errorf("prompt_tokens = %d, want 5", result.Usage.PromptTokens)
	}
}
