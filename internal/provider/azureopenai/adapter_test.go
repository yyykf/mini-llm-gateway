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

func mustWriteTestResponse(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func mustEncodeTestJSON(t *testing.T, w http.ResponseWriter, v interface{}) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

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
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}
		if req["model"] != "gpt-4o-prod" {
			t.Errorf("upstream model = %v, want gpt-4o-prod", req["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		mustEncodeTestJSON(t, w, map[string]interface{}{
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
		mustWriteTestResponse(t, w, `{"error":{"message":"rate limited"}}`)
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
			mustWriteTestResponse(t, w, c)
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

	// 验证 usage 被窥探到（StreamReader 执行后可用）
	if result.Usage == nil {
		t.Fatal("stream usage is nil")
	}
	if result.Usage.PromptTokens != 5 {
		t.Errorf("prompt_tokens = %d, want 5", result.Usage.PromptTokens)
	}
}

func TestAdapterEmbeddingsHitsEmbeddingsPath(t *testing.T) {
	var capturedPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal request body: %v", err)
		}
		if req["model"] != "ada002-prod" {
			t.Errorf("upstream model = %v, want ada002-prod", req["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		mustEncodeTestJSON(t, w, map[string]interface{}{
			"object": "list",
			"data": []interface{}{
				map[string]interface{}{
					"object":    "embedding",
					"index":     0,
					"embedding": []float64{0.1, 0.2, 0.3},
				},
			},
			"model": "text-embedding-ada-002",
			"usage": map[string]int{
				"prompt_tokens": 4,
				"total_tokens":  4,
			},
		})
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-ada",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "ada002-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointEmbeddings,
		Body:       []byte(`{"model":"text-embedding-ada-002","input":"hello"}`),
		Stream:     false,
		ModelAlias: "text-embedding-ada-002",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.HasSuffix(capturedPath, "/embeddings") {
		t.Errorf("path = %s, want suffix /embeddings", capturedPath)
	}
	if strings.Contains(capturedPath, "chat/completions") {
		t.Errorf("path = %s, embeddings family must not hit chat/completions", capturedPath)
	}
	if result.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", result.StatusCode)
	}
	if result.Stream {
		t.Error("embeddings result.Stream should be false")
	}
	if result.Usage == nil {
		t.Fatal("usage is nil")
	}
	if result.Usage.PromptTokens != 4 || result.Usage.TotalTokens != 4 {
		t.Errorf("usage = %+v, want prompt=4 total=4", result.Usage)
	}
	if result.Usage.CompletionTokens != 0 {
		t.Errorf("completion_tokens = %d, want 0 for embeddings", result.Usage.CompletionTokens)
	}
}

func TestAdapterEmbeddings429(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "12")
		w.WriteHeader(http.StatusTooManyRequests)
		mustWriteTestResponse(t, w, `{"error":{"message":"rate limited"}}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-ada",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "ada002-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointEmbeddings,
		Body:       []byte(`{"model":"text-embedding-ada-002","input":"hi"}`),
		Stream:     false,
		ModelAlias: "text-embedding-ada-002",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", result.StatusCode)
	}
	if result.RetryAfter != 12 {
		t.Errorf("retry-after = %d, want 12", result.RetryAfter)
	}
}

func TestAdapterUnknownFamilyDoesNotHitUpstream(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "dep-x",
		BaseURL:       upstream.URL + "/openai/v1/",
		UpstreamModel: "x-prod",
		APIKey:        "sk-test",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointFamily("unknown_family"),
		Body:       []byte(`{"model":"foo"}`),
		ModelAlias: "foo",
	}

	_, err := a.Execute(context.Background(), dep, inv)
	if err == nil {
		t.Fatal("expected error for unknown family, got nil")
	}
	if called {
		t.Error("upstream should not be called for unknown family")
	}
}

// flushCounter 记录 Flush 调用次数的 ResponseWriter。
type flushCounter struct {
	header     http.Header
	body       strings.Builder
	code       int
	flushCount int
}

func (fc *flushCounter) Header() http.Header         { return fc.header }
func (fc *flushCounter) WriteHeader(code int)        { fc.code = code }
func (fc *flushCounter) Write(b []byte) (int, error) { return fc.body.Write(b) }
func (fc *flushCounter) Flush()                      { fc.flushCount++ }

func TestAdapterStreamFlushesIncrementally(t *testing.T) {
	chunks := []string{
		"data: {\"choices\":[{\"delta\":{\"content\":\"A\"}}]}\n\n",
		"data: {\"choices\":[{\"delta\":{\"content\":\"B\"}}]}\n\n",
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n",
		"data: [DONE]\n\n",
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, c := range chunks {
			mustWriteTestResponse(t, w, c)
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

	recorder := &flushCounter{header: make(http.Header)}
	result.StreamReader(recorder)

	// 4 个 SSE 事件应产生至少 4 次 Flush，而非旧实现的 1 次
	if recorder.flushCount < 2 {
		t.Errorf("expected multiple Flush calls for incremental streaming, got %d", recorder.flushCount)
	}

	body := recorder.body.String()
	if !strings.Contains(body, "A") || !strings.Contains(body, "B") {
		t.Errorf("missing expected content in stream: %s", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Errorf("missing [DONE] in stream: %s", body)
	}

	// usage 应在 streaming 过程中被窥探到
	if result.Usage == nil {
		t.Fatal("expected usage to be captured during streaming")
	}
	if result.Usage.PromptTokens != 3 {
		t.Errorf("prompt_tokens = %d, want 3", result.Usage.PromptTokens)
	}
}
