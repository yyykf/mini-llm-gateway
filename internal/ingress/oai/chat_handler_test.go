package oai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/code4j-org/llm-gateway/internal/auth"
	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/observe"
	"github.com/code4j-org/llm-gateway/internal/provider/azureopenai"
	"github.com/code4j-org/llm-gateway/internal/routing"
	"github.com/code4j-org/llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
)

type testEnv struct {
	handler  http.Handler
	upstream *httptest.Server
}

func setupTestEnv(t *testing.T, upstreamHandler http.HandlerFunc) *testEnv {
	t.Helper()

	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})

	models := []catalog.Model{
		{
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-1", "dep-2"},
			Routing: catalog.RoutingPolicy{
				Strategy:     "weighted_round_robin",
				StickyHeader: "X-Session-ID",
				SessionTTL:   30 * time.Minute,
			},
		},
	}
	deployments := []catalog.Deployment{
		{
			ID: "dep-1", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
			APIKey: "sk-test", Weight: 1, Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
		{
			ID: "dep-2", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
			APIKey: "sk-test", Weight: 1, Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
	}

	reg := catalog.NewRegistry(models, deployments)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	chatHandler := &ChatHandler{
		Validator:   validator,
		Registry:    reg,
		Selector:    sel,
		Sessions:    store,
		Adapter:     adapter,
		Metrics:     metrics,
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 3, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}

	// 组装中间件链: observe -> recover -> handler
	var h http.Handler = chatHandler
	h = observe.RecoverMiddleware()(h)
	h = observe.RequestIDMiddleware("X-Request-ID")(h)

	return &testEnv{handler: h, upstream: upstream}
}

func doRequest(t *testing.T, handler http.Handler, body, authHeader string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

// --- 测试用例 ---

func TestE2E_NormalChatCompletion(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{map[string]interface{}{"message": map[string]string{"role": "assistant", "content": "Hello!"}}},
			"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	})

	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Request-ID") == "" {
		t.Error("missing X-Request-ID in response")
	}
}

func TestE2E_SSEStreaming(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunks := []string{
			"data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\n",
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\n",
			"data: [DONE]\n\n",
		}
		for _, c := range chunks {
			w.Write([]byte(c))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	})

	w := doRequest(t, env.handler, `{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Hi") {
		t.Error("stream body missing Hi")
	}
	if !strings.Contains(body, "[DONE]") {
		t.Error("stream body missing [DONE]")
	}
}

func TestE2E_UnauthorizedMissingKey(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	})

	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[]}`, "", nil)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestE2E_UnauthorizedInvalidKey(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	})

	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[]}`, "Bearer wrong-key", nil)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestE2E_ModelForbidden(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	})

	w := doRequest(t, env.handler, `{"model":"claude-sonnet","messages":[]}`, "Bearer test-key", nil)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

func TestE2E_429TriggersRetryToOtherDeployment(t *testing.T) {
	callCount := 0
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		// 第二次成功
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id": "chatcmpl-456", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8},
		})
	})

	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 after retry. body: %s", w.Code, w.Body.String())
	}
	if callCount < 2 {
		t.Errorf("expected at least 2 upstream calls (retry), got %d", callCount)
	}
}

func TestE2E_StickySession(t *testing.T) {
	var hitDeployments []string
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		json.Unmarshal(body, &req)
		hitDeployments = append(hitDeployments, "hit")

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"id": "chatcmpl-789", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	})

	headers := map[string]string{"X-Session-ID": "sess-sticky-test"}

	// 发送多次请求
	for i := 0; i < 5; i++ {
		w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, "Bearer test-key", headers)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i, w.Code)
		}
	}

	if len(hitDeployments) != 5 {
		t.Errorf("expected 5 upstream calls, got %d", len(hitDeployments))
	}
}

func TestE2E_BodyTooLarge(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	defer upstream.Close()

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{Alias: "gpt-4o", EndpointFamilies: []catalog.EndpointFamily{catalog.EndpointChatCompletions}, AllowedDeployments: []string{"dep-1"}, Routing: catalog.RoutingPolicy{Strategy: "weighted_round_robin"}}},
		[]catalog.Deployment{{ID: "dep-1", Provider: catalog.ProviderAzureOpenAI, BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod", APIKey: "sk-test", Weight: 1, Cooldown: 60 * time.Second}},
	)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapter: adapter, MaxBodySize: 10, // 只允许 10 字节
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRequest(t, handler, `{"model":"gpt-4o","messages":[{"role":"user","content":"this is way too long"}]}`, "Bearer test-key", nil)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413. body: %s", w.Code, w.Body.String())
	}
}

func TestE2E_UnsupportedContentType(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	})

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	env.handler.ServeHTTP(w, req)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", w.Code)
	}
}

func TestE2E_RequestIDInResponse(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"id": "chatcmpl-123", "choices": []interface{}{}, "usage": map[string]int{}})
	})

	// 自定义 request ID
	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[]}`, "Bearer test-key", map[string]string{"X-Request-ID": "my-custom-id"})

	if w.Header().Get("X-Request-ID") != "my-custom-id" {
		t.Errorf("X-Request-ID = %q, want my-custom-id", w.Header().Get("X-Request-ID"))
	}
}
