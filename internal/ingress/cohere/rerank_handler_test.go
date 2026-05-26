package cohere

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/auth"
	"github.com/yyykf/mini-llm-gateway/internal/catalog"
	"github.com/yyykf/mini-llm-gateway/internal/observe"
	"github.com/yyykf/mini-llm-gateway/internal/provider"
	"github.com/yyykf/mini-llm-gateway/internal/provider/jina"
	"github.com/yyykf/mini-llm-gateway/internal/routing"
	"github.com/yyykf/mini-llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type rerankTestEnv struct {
	handler  http.Handler
	upstream *httptest.Server
	metrics  *observe.Metrics
	store    *session.Store
	cooldown *routing.CooldownTracker
}

type rerankEnvOpts struct {
	extraDeployments []catalog.Deployment
	extraAllowed     []string
	retryStatuses    []int
	maxAttempts      int
	maxBodySize      int64
}

func setupRerankEnv(t *testing.T, upstream *httptest.Server, opts rerankEnvOpts) *rerankTestEnv {
	t.Helper()

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"jina-reranker-v2": {}}},
	})

	allowed := append([]string{"jina-rerank-1", "jina-rerank-2"}, opts.extraAllowed...)
	models := []catalog.Model{
		{
			Alias:              "jina-reranker-v2",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointRerank},
			AllowedDeployments: allowed,
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		},
		{
			Alias:              "gpt-4o",
			EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
			AllowedDeployments: []string{"jina-rerank-1"},
			Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
		},
	}
	deployments := []catalog.Deployment{
		{
			ID: "jina-rerank-1", Provider: catalog.ProviderJina,
			BaseURL: upstream.URL + "/v1/", UpstreamModel: "jina-reranker-v2-base-multilingual",
			APIKey: "jina-key-1", Weight: 1, Capabilities: []string{"rerank"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
		{
			ID: "jina-rerank-2", Provider: catalog.ProviderJina,
			BaseURL: upstream.URL + "/v1/", UpstreamModel: "jina-reranker-v2-base-multilingual",
			APIKey: "jina-key-2", Weight: 1, Capabilities: []string{"rerank"},
			Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
		},
	}
	deployments = append(deployments, opts.extraDeployments...)

	reg := catalog.NewRegistry(models, deployments)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderJina: jina.NewAdapter(&http.Client{Timeout: 5 * time.Second}),
	}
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

	h := &RerankHandler{
		Validator:   validator,
		Registry:    reg,
		Selector:    sel,
		Adapters:    adapters,
		Metrics:     metrics,
		MaxBodySize: maxBody,
		RetryConfig: RetrySettings{MaxAttempts: maxAttempts, RetryStatuses: retryStatuses},
	}

	var handler http.Handler = h
	handler = observe.RecoverMiddleware()(handler)
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	return &rerankTestEnv{
		handler: handler, upstream: upstream, metrics: metrics, store: store, cooldown: ct,
	}
}

func doRerankRequest(t *testing.T, handler http.Handler, body, authHeader string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/rerank", strings.NewReader(body))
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

func writeRerankOK(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"model": "jina-reranker-v2-base-multilingual",
		"usage": map[string]int{"total_tokens": 42},
		"results": []interface{}{
			map[string]interface{}{"index": 0, "relevance_score": 0.9},
			map[string]interface{}{"index": 1, "relevance_score": 0.4},
		},
	}); err != nil {
		t.Fatalf("encode upstream response: %v", err)
	}
}

// --- 测试用例 ---

func TestE2E_RerankHappyPath(t *testing.T) {
	var capturedPath, capturedAuth string
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		capturedBody, _ = io.ReadAll(r.Body)
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	body := `{"model":"jina-reranker-v2","query":"q","documents":["a","b"],"top_n":2}`
	w := doRerankRequest(t, env.handler, body, "Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}
	if !strings.HasSuffix(capturedPath, "/rerank") {
		t.Errorf("upstream path = %s, want suffix /rerank", capturedPath)
	}
	if capturedAuth != "Bearer jina-key-1" && capturedAuth != "Bearer jina-key-2" {
		t.Errorf("upstream auth = %q, want Bearer jina-key-1 or jina-key-2", capturedAuth)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if sent["model"] != "jina-reranker-v2-base-multilingual" {
		t.Errorf("upstream model = %v, want jina-reranker-v2-base-multilingual", sent["model"])
	}
	if w.Header().Get("X-Request-ID") == "" {
		t.Error("response missing X-Request-ID")
	}
	// 响应 body 透传
	if !strings.Contains(w.Body.String(), "relevance_score") {
		t.Errorf("response body not passthrough: %s", w.Body.String())
	}
}

func TestE2E_RerankMissingModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler, `{"query":"q","documents":["a"]}`, "Bearer test-key", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestE2E_RerankEmptyModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler, `{"model":"","query":"q"}`, "Bearer test-key", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestE2E_RerankNonJSONBody(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler, `not-json`, "Bearer test-key", nil)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
}

func TestE2E_RerankUnsupportedContentType(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	req := httptest.NewRequest(http.MethodPost, "/v1/rerank", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	env.handler.ServeHTTP(w, req)

	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status = %d, want 415", w.Code)
	}
}

func TestE2E_RerankBodyTooLarge(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{maxBodySize: 10})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"some query","documents":["a","b"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", w.Code)
	}
}

func TestE2E_RerankUnauthorized(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`, "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}

	w = doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer wrong-key", nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestE2E_RerankModelForbidden(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"unknown-model","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", w.Code)
	}
}

func TestE2E_RerankAliasNotRegistered(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	// key 允许 "not-in-registry"，但 registry 里没这个 alias
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"not-in-registry": {}}},
	})
	reg := catalog.NewRegistry(nil, nil)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderJina: jina.NewAdapter(&http.Client{}),
	}

	h := &RerankHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: adapters, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRerankRequest(t, handler,
		`{"model":"not-in-registry","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestE2E_RerankFamilyMismatch(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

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
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderJina: jina.NewAdapter(&http.Client{}),
	}

	h := &RerankHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: adapters, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRerankRequest(t, handler,
		`{"model":"gpt-4o","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestE2E_RerankNoCapableDeployment(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called")
	}))
	t.Cleanup(upstream.Close)

	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"jina-reranker-v2": {}}},
	})
	models := []catalog.Model{{
		Alias:              "jina-reranker-v2",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointRerank},
		AllowedDeployments: []string{"dep-only-embeddings"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-only-embeddings", Provider: catalog.ProviderJina,
		BaseURL: upstream.URL + "/v1/", UpstreamModel: "x",
		APIKey: "sk", Weight: 1, Capabilities: []string{"embeddings"},
		Cooldown: 60 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderJina: jina.NewAdapter(&http.Client{}),
	}

	h := &RerankHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: adapters, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRerankRequest(t, handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", w.Code)
	}
}

func TestE2E_RerankCapabilityFilterIgnoresIneligible(t *testing.T) {
	hits := 0
	var hitModels []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		_ = json.Unmarshal(body, &req)
		if m, ok := req["model"].(string); ok {
			hitModels = append(hitModels, m)
		}
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	embeddingsOnlyDep := catalog.Deployment{
		ID: "dep-embeddings-only", Provider: catalog.ProviderJina,
		BaseURL: upstream.URL + "/v1/", UpstreamModel: "should-never-be-used",
		APIKey: "sk-embeddings", Weight: 100,
		Capabilities: []string{"embeddings"},
		Cooldown:     60 * time.Second,
	}
	env := setupRerankEnv(t, upstream, rerankEnvOpts{
		extraDeployments: []catalog.Deployment{embeddingsOnlyDep},
		extraAllowed:     []string{"dep-embeddings-only"},
	})

	body := `{"model":"jina-reranker-v2","query":"q","documents":["a"]}`
	for i := 0; i < 10; i++ {
		w := doRerankRequest(t, env.handler, body, "Bearer test-key", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d", i, w.Code)
		}
	}
	if hits != 10 {
		t.Errorf("hits = %d, want 10", hits)
	}
	for _, m := range hitModels {
		if m == "should-never-be-used" {
			t.Error("capability filter failed: embeddings-only deployment was hit")
		}
	}
}

func TestE2E_Rerank429TriggersRetryAndCooldown(t *testing.T) {
	callCount := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 after retry. body: %s", w.Code, w.Body.String())
	}
	if callCount < 2 {
		t.Errorf("expected at least 2 upstream calls, got %d", callCount)
	}
	cooled := env.cooldown.IsCooling("jina-rerank-1") || env.cooldown.IsCooling("jina-rerank-2")
	if !cooled {
		t.Error("expected at least one deployment cooling after 429")
	}
}

func TestE2E_RerankAllDeploymentsExhausted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{maxAttempts: 3, retryStatuses: []int{429}})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503. body: %s", w.Code, w.Body.String())
	}
}

func TestE2E_RerankTransportErrorTriggersCooldown(t *testing.T) {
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
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"jina-reranker-v2": {}}},
	})
	models := []catalog.Model{{
		Alias:              "jina-reranker-v2",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointRerank},
		AllowedDeployments: []string{"dep-bad"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-bad", Provider: catalog.ProviderJina,
		BaseURL: badUpstream.URL + "/v1/", UpstreamModel: "x",
		APIKey: "sk", Weight: 1, Capabilities: []string{"rerank"},
		Cooldown: 60 * time.Second, Timeout: 1 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	ct := routing.NewCooldownTracker()
	sel := routing.NewSelector(store, ct)
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderJina: jina.NewAdapter(&http.Client{Timeout: 2 * time.Second}),
	}

	h := &RerankHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: adapters, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 2, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRerankRequest(t, handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)

	if w.Code == http.StatusOK {
		t.Fatal("expected request to fail against bad upstream")
	}
	if !ct.IsCooling("dep-bad") {
		t.Error("expected dep-bad cooling after transport error")
	}
}

func TestE2E_RerankNonRetryableStatusPassthrough(t *testing.T) {
	upstreamCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"missing documents"}}`))
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q"}`,
		"Bearer test-key", nil)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 passthrough", w.Code)
	}
	if upstreamCalls != 1 {
		t.Errorf("upstream calls = %d, want 1 (no retry on 400)", upstreamCalls)
	}
	if !strings.Contains(w.Body.String(), "missing documents") {
		t.Errorf("body not passthrough: %s", w.Body.String())
	}
}

func TestE2E_RerankXSessionIDDoesNotBindStore(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	if env.store.ActiveCount() != 0 {
		t.Fatal("session store should start empty")
	}

	for i := 0; i < 3; i++ {
		w := doRerankRequest(t, env.handler,
			`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
			"Bearer test-key",
			map[string]string{"X-Session-ID": "should-be-ignored"})
		if w.Code != http.StatusOK {
			t.Fatalf("call %d: status = %d", i, w.Code)
		}
	}
	if n := env.store.ActiveCount(); n != 0 {
		t.Errorf("session store ActiveCount = %d, want 0", n)
	}
}

func TestE2E_RerankMetricsOnSuccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	got := testutil.ToFloat64(env.metrics.RequestsTotal.WithLabelValues("jina-reranker-v2", "app-a", "200"))
	if got != 1 {
		t.Errorf("RequestsTotal = %v, want 1", got)
	}

	prompt := testutil.ToFloat64(env.metrics.TokensPrompt.WithLabelValues("jina-reranker-v2", "jina-rerank-1")) +
		testutil.ToFloat64(env.metrics.TokensPrompt.WithLabelValues("jina-reranker-v2", "jina-rerank-2"))
	if prompt != 42 {
		t.Errorf("TokensPrompt sum = %v, want 42", prompt)
	}
}

func TestE2E_RerankRetryMetricOn429(t *testing.T) {
	callCount := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
			return
		}
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	w := doRerankRequest(t, env.handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 after retry. body: %s", w.Code, w.Body.String())
	}

	total := testutil.ToFloat64(env.metrics.RetryTotal.WithLabelValues("jina-rerank-1", "status_429")) +
		testutil.ToFloat64(env.metrics.RetryTotal.WithLabelValues("jina-rerank-2", "status_429"))
	if total != 1 {
		t.Errorf("RetryTotal sum = %v, want 1", total)
	}
}

func TestE2E_RerankAdapterMapMissReturns502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should not be called when adapter missing")
	}))
	t.Cleanup(upstream.Close)

	// 配置中 deployment 是 jina，但 adapter map 里只有 azure_openai——
	// 应当落到 handler 的最后一道防御。
	validator := auth.NewKeyValidator([]auth.Key{
		{ID: "app-a", Value: "test-key", AllowedModels: map[string]struct{}{"jina-reranker-v2": {}}},
	})
	models := []catalog.Model{{
		Alias:              "jina-reranker-v2",
		EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointRerank},
		AllowedDeployments: []string{"dep-jina"},
		Routing:            catalog.RoutingPolicy{Strategy: "weighted_round_robin"},
	}}
	deps := []catalog.Deployment{{
		ID: "dep-jina", Provider: catalog.ProviderJina,
		BaseURL: upstream.URL + "/v1/", UpstreamModel: "x",
		APIKey: "sk", Weight: 1, Capabilities: []string{"rerank"},
		Cooldown: 60 * time.Second,
	}}
	reg := catalog.NewRegistry(models, deps)
	store := session.NewStore()
	sel := routing.NewSelector(store, routing.NewCooldownTracker())
	adapters := map[catalog.ProviderKind]provider.Adapter{} // 空 map！

	h := &RerankHandler{
		Validator: validator, Registry: reg, Selector: sel,
		Adapters: adapters, MaxBodySize: 10 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}
	var handler http.Handler = h
	handler = observe.RequestIDMiddleware("X-Request-ID")(handler)

	w := doRerankRequest(t, handler,
		`{"model":"jina-reranker-v2","query":"q","documents":["a"]}`,
		"Bearer test-key", nil)
	if w.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", w.Code)
	}
}

func TestE2E_RerankPassesThroughUnknownFields(t *testing.T) {
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		writeRerankOK(t, w)
	}))
	t.Cleanup(upstream.Close)

	env := setupRerankEnv(t, upstream, rerankEnvOpts{})

	body := `{"model":"jina-reranker-v2","query":"q","documents":[{"text":"a"},{"text":"b"}],"top_n":1,"return_documents":true,"custom":"x"}`
	w := doRerankRequest(t, env.handler, body, "Bearer test-key", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	var sent map[string]interface{}
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if sent["model"] != "jina-reranker-v2-base-multilingual" {
		t.Errorf("upstream model = %v, want upstream model", sent["model"])
	}
	if sent["query"] != "q" {
		t.Errorf("query lost")
	}
	if _, ok := sent["documents"]; !ok {
		t.Errorf("documents lost")
	}
	if sent["custom"] != "x" {
		t.Errorf("unknown field lost")
	}
	if sent["return_documents"] != true {
		t.Errorf("return_documents lost: %v", sent["return_documents"])
	}
	if got := sent["top_n"]; got != float64(1) {
		t.Errorf("top_n = %v, want 1", got)
	}
}
