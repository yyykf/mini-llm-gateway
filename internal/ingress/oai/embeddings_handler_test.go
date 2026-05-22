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

type embeddingsTestEnv struct {
	handler  http.Handler
	upstream *httptest.Server
	metrics  *observe.Metrics
	store    *session.Store
	cooldown *routing.CooldownTracker
}

type embeddingsEnvOpts struct {
	// extraDeployments：除默认两个 embedding deployment 外加入的 deployment，
	// 用于测试「部分 deployment 不具备能力时正确过滤」的场景
	extraDeployments []catalog.Deployment
	// extraAllowed：将 extraDeployments 一并写进 allow list
	extraAllowed []string
	// retryStatuses：覆盖默认 retry 状态码集合
	retryStatuses []int
	// maxAttempts：覆盖默认 max attempts
	maxAttempts int
	// maxBodySize：覆盖默认 10MB body 上限
	maxBodySize int64
}

func setupEmbeddingsEnv(t *testing.T, upstream *httptest.Server, opts embeddingsEnvOpts) *embeddingsTestEnv {
	t.Helper()

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"text-embedding-ada-002": {}}},
	})

	allowed := append([]string{"dep-ada-1", "dep-ada-2"}, opts.extraAllowed...)
	models := []catalog.Model{
		{
			Alias:              "text-embedding-ada-002",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointEmbeddings},
			AllowedDeployments: allowed,
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		},
		{
			// 用于测试「alias 不支持 embeddings family」的场景
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"dep-ada-1"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		},
	}
	deployments := []catalog.Deployment{
		{
			ID: "dep-ada-1", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "ada002-prod",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"embeddings"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
		{
			ID: "dep-ada-2", Provider: catalog.ProviderAzureOpenAI,
			BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "ada002-prod",
			APIKey: "sk-test", Weight: 1, Capabilities: []string{"embeddings"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
	}
	deployments = append(deployments, opts.extraDeployments...)

	reg := catalog.NewRegistry(models, deployments)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	maxAttempts := opts.maxAttempts
	if maxAttempts == 0 {
		maxAttempts = 3
	}
	retryStatuses := opts.retryStatuses
	if retryStatuses == nil {
		retryStatuses = []int{429, 500, 502, 503, 504}
	}

	maxBody := opts.maxBodySize
	if maxBody == 0 {
		maxBody = 10 * 1024 * 1024
	}
	h := &EmbeddingsHandler{
		Validator: validator,
		Registry:  reg,
		Selector:  sel,
		Adapters: map[catalog.ProviderKind]provider.Adapter{
			catalog.ProviderAzureOpenAI: adapter,
		},
		Metrics:     metrics,
		MaxBodySize: maxBody,
		RetryConfig: RetrySettings{MaxAttempts: maxAttempts, RetryStatuses: retryStatuses},
	}

	var handler http.Handler = h
	handler = observe.RecoverMiddleware()(handler)
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	return &embeddingsTestEnv{
		handler: handler, upstream: upstream, metrics: metrics, store: store, cooldown: ct,
	}
}

func doEmbeddingsRequest(t *testing.T, handler http.Handler, body, authHeader string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body))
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

func writeEmbeddingsOK(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"object": "list",
		"data": []interface{}{
			map[string]interface{}{
				"object":    "embedding",
				"index":     0,
				"embedding": []float64{0.1, 0.2, 0.3},
			},
		},
		"model": "text-embedding-ada-002",
		"usage": map[string]int{"prompt_tokens": 4, "total_tokens": 4},
	}); err != nil {
		t.Fatalf("encode upstream response: %v", err)
	}
}

// --- 测试用例 ---

func TestE2E_EmbeddingsHappyPath(t *testing.T) {
	var capturedPath, capturedAuth string
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		capturedBody, _ = io.ReadAll(r.Body)
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	body := `{"model":"text-embedding-ada-002","input":"hello"}`
	w := doEmbeddingsRequest(t, env.handler, body, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}
	if !strings.HasSuffix(capturedPath, "/embeddings") {
		t.Errorf("upstream path = %s, want suffix /embeddings", capturedPath)
	}
	if capturedAuth != "Bearer sk-test" {
		t.Errorf("upstream auth = %q, want Bearer sk-test", capturedAuth)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if sent["model"] != "ada002-prod" {
		t.Errorf("upstream model = %v, want ada002-prod", sent["model"])
	}
	if w.Header().Get("X-Request-ID") == "" {
		t.Error("response missing X-Request-ID")
	}
}

func TestE2E_EmbeddingsMissingModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler, `{"input":"hi"}`, "Bearer test-key", nil)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestE2E_EmbeddingsEmptyModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler, `{"model":"","input":"hi"}`, "Bearer test-key", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestE2E_EmbeddingsUnsupportedContentType(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	env.handler.ServeHTTP(w, req)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", w.Code)
	}
}

func TestE2E_EmbeddingsBodyTooLarge(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{maxBodySize: 10})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"this is a very long text"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", w.Code)
	}
}

func TestE2E_EmbeddingsUnauthorized(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}

	w = doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer wrong-key", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestE2E_EmbeddingsModelForbidden(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"unknown-model","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

func TestE2E_EmbeddingsFamilyMismatch(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	// 单独构造：key 允许 gpt-4o（chat-only model），但请求的是 embeddings 入口
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"gpt-4o": {}}},
	})
	models := []catalog.Model{{
		Alias:              "gpt-4o",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
		AllowedDeployments: []string{"dep-1"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-1", Provider: catalog.ProviderAzureOpenAI,
		BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
		APIKey: "sk", Weight: 1, Capabilities: []string{"chat_completions"},
		Cooldown: 60 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &EmbeddingsHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter}, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doEmbeddingsRequest(t, handler,
		`{"model":"gpt-4o","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 model_not_found", w.Code)
	}
}

func TestE2E_EmbeddingsNoCapableDeployment(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	// 配置 alias 声明了 embeddings family，但 deployment.capabilities 全部不含 embeddings
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"text-embedding-ada-002": {}}},
	})
	models := []catalog.Model{{
		Alias:              "text-embedding-ada-002",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointEmbeddings},
		AllowedDeployments: []string{"dep-only-chat"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-only-chat", Provider: catalog.ProviderAzureOpenAI,
		BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "ada002-prod",
		APIKey: "sk", Weight: 1, Capabilities: []string{"chat_completions"},
		Cooldown: 60 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 5 * time.Second})

	h := &EmbeddingsHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter}, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doEmbeddingsRequest(t, handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", w.Code)
	}
}

func TestE2E_EmbeddingsCapabilityFilterIgnoresIneligible(t *testing.T) {
	hits := 0
	var hitDeploymentModels []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		hitDeploymentModels = append(hitDeploymentModels, req["model"].(string))
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	// 在 allow list 里加一个仅有 chat_completions 的 deployment
	chatOnlyDep := catalog.Deployment{
		ID: "dep-chat-only", Provider: catalog.ProviderAzureOpenAI,
		BaseURL: upstream.URL + "/openai/v1/", UpstreamModel: "should-never-be-used",
		APIKey: "sk-chat-only", Weight: 100, // 高权重——若过滤失效会被命中
		Capabilities: []string{"chat_completions"},
		Cooldown:     60 * time.Second,
	}
	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{
		extraDeployments: []catalog.Deployment{chatOnlyDep},
		extraAllowed:     []string{"dep-chat-only"},
	})

	body := `{"model":"text-embedding-ada-002","input":"hi"}`
	for i := 0; i < 10; i++ {
		w := doEmbeddingsRequest(t, env.handler, body, "Bearer test-key", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d", i, w.Code)
		}
	}

	if hits != 10 {
		t.Errorf("hits = %d, want 10", hits)
	}
	for _, m := range hitDeploymentModels {
		if m == "should-never-be-used" {
			t.Errorf("upstream got upstream_model from chat-only deployment, capability filter failed")
		}
	}
}

func TestE2E_Embeddings429TriggersRetryAndCooldown(t *testing.T) {
	callCount := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 after retry. body: %s", w.Code, w.Body.String())
	}
	if callCount < 2 {
		t.Errorf("expected at least 2 upstream calls, got %d", callCount)
	}
	// 至少有一个 deployment 被冷却
	cooled := env.cooldown.IsCooling("dep-ada-1") || env.cooldown.IsCooling("dep-ada-2")
	if !cooled {
		t.Error("expected at least one deployment to be cooling after 429")
	}
}

func TestE2E_EmbeddingsTransportErrorTriggersCooldown(t *testing.T) {
	badUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("server doesn't support hijacking")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatalf("hijack: %v", err)
		}
		conn.Close()
	}))
	t.Cleanup(badUpstream.Close)

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"text-embedding-ada-002": {}}},
	})
	models := []catalog.Model{{
		Alias:              "text-embedding-ada-002",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointEmbeddings},
		AllowedDeployments: []string{"dep-bad"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-bad", Provider: catalog.ProviderAzureOpenAI,
		BaseURL: badUpstream.URL + "/openai/v1/", UpstreamModel: "ada002-prod",
		APIKey: "sk", Weight: 1, Capabilities: []string{"embeddings"},
		Cooldown: 60 * time.Second, Timeout: 1 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 2 * time.Second})

	h := &EmbeddingsHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: adapter}, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 2, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doEmbeddingsRequest(t, handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code == http.StatusOK {
		t.Fatal("expected request to fail against bad upstream")
	}
	if !ct.IsCooling("dep-bad") {
		t.Error("expected dep-bad to be cooling after transport error")
	}
}

func TestE2E_EmbeddingsNonRetryableStatusPassthrough(t *testing.T) {
	upstreamCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"input too long"}}`))
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 passthrough", w.Code)
	}
	if upstreamCalls != 1 {
		t.Errorf("upstream calls = %d, want 1 (no retry on 400)", upstreamCalls)
	}
	if !strings.Contains(w.Body.String(), "input too long") {
		t.Errorf("response body should be passthrough, got: %s", w.Body.String())
	}
}

func TestE2E_EmbeddingsStreamFieldDoesNotTriggerSSE(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi","stream":true}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if w.Header().Get("X-Accel-Buffering") != "" {
		t.Errorf("X-Accel-Buffering should not be set on embeddings response, got %q", w.Header().Get("X-Accel-Buffering"))
	}
	// 响应体应是完整 JSON，不含 SSE 数据帧前缀
	if strings.HasPrefix(strings.TrimSpace(w.Body.String()), "data:") {
		t.Errorf("response should not be SSE format, got: %s", w.Body.String())
	}
}

func TestE2E_EmbeddingsPassesThroughUnknownFields(t *testing.T) {
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	body := `{"model":"text-embedding-ada-002","input":"hello","dimensions":256,"encoding_format":"float","user":"u-1"}`
	w := doEmbeddingsRequest(t, env.handler, body, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	var sent map[string]interface{}
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	// model 应被替换；其余未知字段 MUST 原样保留
	if sent["model"] != "ada002-prod" {
		t.Errorf("upstream model = %v, want ada002-prod", sent["model"])
	}
	if got := sent["dimensions"]; got != float64(256) {
		t.Errorf("upstream dimensions = %v, want 256", got)
	}
	if sent["encoding_format"] != "float" {
		t.Errorf("upstream encoding_format = %v, want float", sent["encoding_format"])
	}
	if sent["user"] != "u-1" {
		t.Errorf("upstream user = %v, want u-1", sent["user"])
	}
}

func TestE2E_EmbeddingsAllDeploymentsExhausted(t *testing.T) {
	// 让所有 attempt 都 429，最终所有候选 deployment 都被排除
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	t.Cleanup(upstream.Close)

	// 默认 2 个 embeddings deployment + maxAttempts=3 → 第 3 次 select 时 ExcludeIDs 已经覆盖全部候选
	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{
		maxAttempts:   3,
		retryStatuses: []int{429},
	})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)

	// 全部候选耗尽时，最后一次循环会因 select 找不到候选直接返回 503 no_available_deployment。
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503. body: %s", w.Code, w.Body.String())
	}
}

func TestE2E_EmbeddingsMetricsOnSuccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEmbeddingsOK(t, w) // 上游 usage = {prompt_tokens:4, total_tokens:4}
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	got := testutil.ToFloat64(env.metrics.RequestsTotal.WithLabelValues("text-embedding-ada-002", "app-a", "200"))
	if got != 1 {
		t.Errorf("RequestsTotal = %v, want 1", got)
	}

	// embeddings 一定命中 dep-ada-1 或 dep-ada-2 之一
	prompt := testutil.ToFloat64(env.metrics.TokensPrompt.WithLabelValues("text-embedding-ada-002", "dep-ada-1")) +
		testutil.ToFloat64(env.metrics.TokensPrompt.WithLabelValues("text-embedding-ada-002", "dep-ada-2"))
	if prompt != 4 {
		t.Errorf("TokensPrompt sum = %v, want 4", prompt)
	}

	// embeddings 不应增加 TokensCompletion
	completion := testutil.ToFloat64(env.metrics.TokensCompletion.WithLabelValues("text-embedding-ada-002", "dep-ada-1")) +
		testutil.ToFloat64(env.metrics.TokensCompletion.WithLabelValues("text-embedding-ada-002", "dep-ada-2"))
	if completion != 0 {
		t.Errorf("TokensCompletion sum = %v, want 0", completion)
	}
}

func TestE2E_EmbeddingsRetryMetricOn429(t *testing.T) {
	callCount := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	w := doEmbeddingsRequest(t, env.handler,
		`{"model":"text-embedding-ada-002","input":"hi"}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 after retry. body: %s", w.Code, w.Body.String())
	}

	// 第一次命中 429 的那个 deployment 应该有一次 retry 计数
	total := testutil.ToFloat64(env.metrics.RetryTotal.WithLabelValues("dep-ada-1", "status_429")) +
		testutil.ToFloat64(env.metrics.RetryTotal.WithLabelValues("dep-ada-2", "status_429"))
	if total != 1 {
		t.Errorf("RetryTotal sum = %v, want 1", total)
	}
}

func TestE2E_EmbeddingsXSessionIDDoesNotBindStore(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeEmbeddingsOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupEmbeddingsEnv(t, upstream, embeddingsEnvOpts{})

	if env.store.ActiveCount() != 0 {
		t.Fatal("session store should start empty")
	}

	for i := 0; i < 3; i++ {
		w := doEmbeddingsRequest(t, env.handler,
			`{"model":"text-embedding-ada-002","input":"hi"}`,
			"Bearer test-key",
			map[string]string{"X-Session-ID": "should-be-ignored"})
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d", i, w.Code)
		}
	}

	if n := env.store.ActiveCount(); n != 0 {
		t.Errorf("session store ActiveCount = %d, want 0 (embeddings must not bind sessions)", n)
	}
}
