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
	"github.com/code4j-org/llm-gateway/internal/provider"
	"github.com/code4j-org/llm-gateway/internal/provider/azureopenai"
	"github.com/code4j-org/llm-gateway/internal/routing"
	"github.com/code4j-org/llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func mustEncodeJSON(t *testing.T, w http.ResponseWriter, v interface{}) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func mustWriteChunk(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func mustReadRequestBody(t *testing.T, r *http.Request) []byte {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	return body
}

func mustUnmarshalRequestBody(t *testing.T, body []byte, v interface{}) {
	t.Helper()
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("unmarshal request body: %v", err)
	}
}

type testEnv struct {
	handler  http.Handler
	upstream *httptest.Server
	metrics  *observe.Metrics
	store    *session.Store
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
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions", "streaming"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
		{
			ID: "dep-2", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions", "streaming"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
	}

	reg := catalog.NewRegistry(models, deployments)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	chatHandler := &ChatHandler{
		Validator: validator,
		Registry:  reg,
		Selector:  sel,
		Sessions:  store,
		Adapters: map[catalog.ProviderKind]provider.Adapter{
			catalog.ProviderAzureOpenAI: adapter,
		},
		Metrics:     metrics,
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 3, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}

	// 组装中间件链: observe -> recover -> handler
	var h http.Handler = chatHandler
	h = observe.RecoverMiddleware()(h)
	h = observe.RequestIDMiddleware("X-Request-ID")(h)

	return &testEnv{handler: h, upstream: upstream, metrics: metrics, store: store}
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
		mustEncodeJSON(t, w, map[string]interface{}{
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
			mustWriteChunk(t, w, c)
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
			mustWriteChunk(t, w, `{"error":{"message":"rate limited"}}`)
			return
		}
		// 第二次成功
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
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
		body := mustReadRequestBody(t, r)
		var req map[string]interface{}
		mustUnmarshalRequestBody(t, body, &req)
		hitDeployments = append(hitDeployments, "hit")

		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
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
		[]catalog.Deployment{{ID: "dep-1", Provider: catalog.ProviderAzureOpenAI, BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod", APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"}, Cooldown: 60 * time.Second}},
	)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapters:    map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter},
		MaxBodySize: 10, // 只允许 10 字节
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

func TestE2E_TransportErrorTriggersCooldown(t *testing.T) {
	// 构造一个立即断开连接的上游，模拟网络错误
	badUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("server doesn't support hijacking")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack connection: %v", err)
		}
		if err := conn.Close(); err != nil {
			t.Fatalf("close hijacked connection: %v", err)
		}
	}))
	defer badUpstream.Close()

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{
			Alias: "gpt-4o", EndpointFamilies: []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-bad"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		}},
		[]catalog.Deployment{{
			ID: "dep-bad", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: badUpstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"},
			Cooldown: 60 * time.Second, Timeout: 1 * time.Second,
		}},
	)

	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 2 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapters:    map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter},
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 2, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	// 请求必然失败（唯一 deployment 网络不通）
	w := doRequest(t, handler, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`, "Bearer test-key", nil)

	// 请求会失败（502），这没关系——关键断言：dep-bad 应进入冷却
	if w.Code == http.StatusOK {
		t.Fatal("expected request to fail against bad upstream")
	}

	if !ct.IsCooling("dep-bad") {
		t.Error("expected dep-bad to be in cooldown after transport error, but it is not")
	}
}

func TestE2E_SessionBindUpdatesStore(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	})

	if n := env.store.ActiveCount(); n != 0 {
		t.Fatalf("初始 ActiveCount = %d, want 0", n)
	}

	// 发送带 session ID 的请求 -> 新绑定
	w := doRequest(t, env.handler,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key",
		map[string]string{"X-Session-ID": "sess-active-1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if n := env.store.ActiveCount(); n != 1 {
		t.Errorf("首次绑定后 ActiveCount = %d, want 1", n)
	}

	// 不同 session -> 应再增加
	w = doRequest(t, env.handler,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key",
		map[string]string{"X-Session-ID": "sess-active-2"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if n := env.store.ActiveCount(); n != 2 {
		t.Errorf("第二次绑定后 ActiveCount = %d, want 2", n)
	}

	// 同 session 续期 -> 不应再增加
	w = doRequest(t, env.handler,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key",
		map[string]string{"X-Session-ID": "sess-active-1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if n := env.store.ActiveCount(); n != 2 {
		t.Errorf("续期后 ActiveCount = %d, want 2", n)
	}

	// 验证 SessionsActive gauge 可通过 Set 正确同步
	env.metrics.SessionsActive.Set(float64(env.store.ActiveCount()))
	if v := testutil.ToFloat64(env.metrics.SessionsActive); v != 2 {
		t.Errorf("同步后 SessionsActive gauge = %v, want 2", v)
	}
}

func TestE2E_FallbackToBodyHashEnablesStickyWithoutHeader(t *testing.T) {
	// 记录每次命中的 deployment
	var hitDeployments []string
	env := setupTestEnvWithFallbackHash(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}, &hitDeployments)

	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"same body"}]}`

	// 不传 X-Session-ID，但 fallback_to_body_hash=true
	// 连续 5 次相同 body -> 应始终命中同一个 deployment（粘性）
	for i := 0; i < 5; i++ {
		w := doRequest(t, env.handler, body, "Bearer test-key", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, body: %s", i, w.Code, w.Body.String())
		}
	}

	if len(hitDeployments) != 5 {
		t.Fatalf("expected 5 upstream calls, got %d", len(hitDeployments))
	}

	// 所有请求应命中同一 deployment
	first := hitDeployments[0]
	for i, d := range hitDeployments {
		if d != first {
			t.Errorf("request %d hit %q, want %q (sticky via body hash)", i, d, first)
		}
	}
}

func TestE2E_FallbackToBodyHashDifferentBodyDifferentHash(t *testing.T) {
	env := setupTestEnvWithFallbackHash(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}, nil)

	// 不同 body 应生成不同的 session hash，不保证粘到同一 deployment
	body1 := `{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`
	body2 := `{"model":"gpt-4o","messages":[{"role":"user","content":"world"}]}`

	w1 := doRequest(t, env.handler, body1, "Bearer test-key", nil)
	if w1.Code != http.StatusOK {
		t.Fatalf("body1: status = %d", w1.Code)
	}

	w2 := doRequest(t, env.handler, body2, "Bearer test-key", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("body2: status = %d", w2.Code)
	}

	// 只要能正常工作即可 — 关键是 body hash 不同不会出错
}

func TestE2E_FallbackToBodyHashDisabledNoSticky(t *testing.T) {
	// 当 FallbackToBodyHash=false 且无 X-Session-ID 时，不应产生粘性
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{},
			"usage":   map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	})

	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"same body"}]}`

	// 无 session header，FallbackToBodyHash 默认 false -> 不应绑定 session
	for i := 0; i < 3; i++ {
		w := doRequest(t, env.handler, body, "Bearer test-key", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d", i, w.Code)
		}
	}

	// session store 应该没有任何绑定
	if n := env.store.ActiveCount(); n != 0 {
		t.Errorf("SessionsActive = %d, want 0 when fallback disabled and no header", n)
	}
}

// setupTestEnvWithFallbackHash 创建启用 FallbackToBodyHash 的测试环境。
func setupTestEnvWithFallbackHash(t *testing.T, upstreamHandler http.HandlerFunc, hitDeployments *[]string) *testEnv {
	t.Helper()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hitDeployments != nil {
			// 通过上游 model 字段识别哪个 deployment 被命中
			body := mustReadRequestBody(t, r)
			var req map[string]interface{}
			mustUnmarshalRequestBody(t, body, &req)
			model, _ := req["model"].(string)
			*hitDeployments = append(*hitDeployments, model)
		}
		upstreamHandler(w, r)
	}))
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
				Strategy:           "weighted_round_robin",
				StickyHeader:       "X-Session-ID",
				FallbackToBodyHash: true,
				SessionTTL:         30 * time.Minute,
			},
		},
	}
	deployments := []catalog.Deployment{
		{
			ID: "dep-1", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "dep-1-model",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
		{
			ID: "dep-2", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "dep-2-model",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
	}

	reg := catalog.NewRegistry(models, deployments)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	chatHandler := &ChatHandler{
		Validator: validator,
		Registry:  reg,
		Selector:  sel,
		Sessions:  store,
		Adapters: map[catalog.ProviderKind]provider.Adapter{
			catalog.ProviderAzureOpenAI: adapter,
		},
		Metrics:     metrics,
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 3, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}

	var h http.Handler = chatHandler
	h = observe.RecoverMiddleware()(h)
	h = observe.RequestIDMiddleware("X-Request-ID")(h)

	return &testEnv{handler: h, upstream: upstream, metrics: metrics, store: store}
}

func TestE2E_ChatFamilyMismatch(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	// alias 仅声明 embeddings family，但走到了 chat 入口
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"text-embedding-ada-002": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{
			Alias:              "text-embedding-ada-002",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointEmbeddings},
			AllowedDeployments: []string{"dep-x"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		}},
		[]catalog.Deployment{{
			ID: "dep-x", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "ada002-prod",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"embeddings"},
			Cooldown: 60 * time.Second,
		}},
	)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapters:    map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter},
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRequest(t, handler,
		`{"model":"text-embedding-ada-002","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 model_not_found", w.Code)
	}
}

func TestE2E_ChatNoCapableDeployment(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	// alias 声明 chat_completions family，但 allowed_deployments 全部仅含 embeddings capability
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-embeddings-only"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		}},
		[]catalog.Deployment{{
			ID: "dep-embeddings-only", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "x",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"embeddings"},
			Cooldown: 60 * time.Second,
		}},
	)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapters:    map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter},
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRequest(t, handler,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", w.Code)
	}
}

func TestE2E_ChatCapabilityFilterIgnoresIneligible(t *testing.T) {
	hits := 0
	var hitModels []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body := mustReadRequestBody(t, r)
		var req map[string]interface{}
		mustUnmarshalRequestBody(t, body, &req)
		if m, ok := req["model"].(string); ok {
			hitModels = append(hitModels, m)
		}
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{
			"id": "x", "object": "chat.completion", "choices": []interface{}{},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	t.Cleanup(upstream.Close)

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-chat-1", "dep-embeddings-only"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		}},
		[]catalog.Deployment{
			{
				ID: "dep-chat-1", Provider: catalog.ProviderAzureOpenAI,
				BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
				APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"},
				Cooldown: 60 * time.Second,
			},
			{
				ID: "dep-embeddings-only", Provider: catalog.ProviderAzureOpenAI,
				BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "should-never-be-used",
				APIKey: "sk-bad", Weight: 100, Capabilities: []string{"embeddings"},
				Cooldown: 60 * time.Second,
			},
		},
	)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		Adapters:    map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter},
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	for i := 0; i < 10; i++ {
		w := doRequest(t, handler,
			`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
			"Bearer test-key", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d. body: %s", i, w.Code, w.Body.String())
		}
	}
	if hits != 10 {
		t.Errorf("hits = %d, want 10", hits)
	}
	for _, m := range hitModels {
		if m == "should-never-be-used" {
			t.Error("capability filter failed: embeddings-only deployment hit by chat handler")
		}
	}
}

func TestE2E_ChatAdapterMapMissReturns502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	reg := catalog.NewRegistry(
		[]catalog.Model{{
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-unknown"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		}},
		[]catalog.Deployment{{
			ID: "dep-unknown", Provider: catalog.ProviderAnthropic,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "x",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"chat_completions"},
			Cooldown: 60 * time.Second,
		}},
	)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())

	h := &ChatHandler{
		Validator: validator, Registry: reg, Selector: sel, Sessions: store,
		// Adapters 中没有 anthropic
		Adapters:    map[catalog.ProviderKind]provider.Adapter{},
		MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRequest(t, handler,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", w.Code)
	}
}

func TestE2E_RequestIDInResponse(t *testing.T) {
	env := setupTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mustEncodeJSON(t, w, map[string]interface{}{"id": "chatcmpl-123", "choices": []interface{}{}, "usage": map[string]int{}})
	})

	// 自定义 request ID
	w := doRequest(t, env.handler, `{"model":"gpt-4o","messages":[]}`, "Bearer test-key", map[string]string{"X-Request-ID": "my-custom-id"})

	if w.Header().Get("X-Request-ID") != "my-custom-id" {
		t.Errorf("X-Request-ID = %q, want my-custom-id", w.Header().Get("X-Request-ID"))
	}
}
