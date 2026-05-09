package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/code4j-org/llm-gateway/internal/config"
	"github.com/code4j-org/llm-gateway/internal/observe"
	"github.com/code4j-org/llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestHealthzReturns200(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, err := StartForTest(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}

	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
}

func TestGracefulShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	addr, err := StartForTest(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}

	// 确认服务正常
	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()

	// 触发 shutdown
	cancel()

	// 等待一小段时间让 shutdown 完成
	time.Sleep(100 * time.Millisecond)

	// shutdown 后应该无法连接
	client := &http.Client{Timeout: 200 * time.Millisecond}
	_, err = client.Get("http://" + addr + "/healthz")
	if err == nil {
		t.Error("expected connection error after shutdown, got nil")
	}
}

func testConfig(upstreamURL string) *config.Config {
	return &config.Config{
		Server: config.ServerConfig{
			Listen:          ":0",
			ReadTimeout:     30 * time.Second,
			WriteTimeout:    300 * time.Second,
			IdleTimeout:     60 * time.Second,
			ShutdownTimeout: 5 * time.Second,
		},
		Auth: config.AuthConfig{
			Keys: []config.KeyConfig{
				{ID: "app-a", Value: "test-key", AllowModels: []string{"gpt-4o", "text-embedding-ada-002"}},
			},
		},
		Models: []config.ModelConfig{
			{
				Alias:              "gpt-4o",
				EndpointFamilies:   []string{"chat_completions"},
				AllowedDeployments: []string{"dep-1"},
				Routing:            config.RoutingConfig{Strategy: "weighted_round_robin", StickyHeader: "X-Session-ID", SessionTTL: 30 * time.Minute},
			},
			{
				Alias:              "text-embedding-ada-002",
				EndpointFamilies:   []string{"embeddings"},
				AllowedDeployments: []string{"dep-ada"},
				Routing:            config.RoutingConfig{Strategy: "weighted_round_robin"},
			},
		},
		Deployments: []config.DeploymentConfig{
			{
				ID: "dep-1", Provider: "azure_openai",
				BaseURL: upstreamURL + "/openai/v1/", UpstreamModel: "gpt-4o-prod",
				APIKey: "sk-test", Weight: 1, Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
			},
			{
				ID: "dep-ada", Provider: "azure_openai",
				BaseURL: upstreamURL + "/openai/v1/", UpstreamModel: "ada002-prod",
				APIKey: "sk-test", Weight: 1, Capabilities: []string{"embeddings"},
				Cooldown: 60 * time.Second, Timeout: 10 * time.Second,
			},
		},
		Observability: config.ObservabilityConfig{
			LogLevel:        "info",
			MetricsEnabled:  true,
			MetricsPath:     "/metrics",
			RequestIDHeader: "X-Request-ID",
		},
		Body:  config.BodyConfig{MaxSize: "10MB"},
		Retry: config.RetryConfig{MaxAttempts: 3, RetryStatuses: []int{429, 500, 502, 503, 504}},
	}
}

func TestBuildHandler_ChatCompletions(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]interface{}{
			"id": "chatcmpl-123", "object": "chat.completion",
			"choices": []interface{}{map[string]interface{}{"message": map[string]string{"role": "assistant", "content": "Hello!"}}},
			"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		}); err != nil {
			t.Fatalf("encode upstream response: %v", err)
		}
	}))
	defer upstream.Close()

	cfg := testConfig(upstream.URL)
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// POST /v1/chat/completions 应该正常工作
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if resp["id"] != "chatcmpl-123" {
		t.Errorf("id = %v, want chatcmpl-123", resp["id"])
	}
}

func TestBuildHandler_Embeddings(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			t.Errorf("upstream path = %s, want suffix /embeddings", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]interface{}{
			"object": "list",
			"data": []interface{}{
				map[string]interface{}{
					"object":    "embedding",
					"index":     0,
					"embedding": []float64{0.1, 0.2},
				},
			},
			"model": "text-embedding-ada-002",
			"usage": map[string]int{"prompt_tokens": 2, "total_tokens": 2},
		}); err != nil {
			t.Fatalf("encode upstream response: %v", err)
		}
	}))
	defer upstream.Close()

	cfg := testConfig(upstream.URL)
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	body := `{"model":"text-embedding-ada-002","input":"hello"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse response: %v", err)
	}
	if resp["object"] != "list" {
		t.Errorf("object = %v, want list", resp["object"])
	}
}

func TestBuildHandler_EmbeddingsRouteRegistered(t *testing.T) {
	// 仅校验 mux 命中 /v1/embeddings 路由（不命中会得到 404，命中会得到 401，因为没带 auth）
	cfg := testConfig("http://unused")
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code == http.StatusNotFound {
		t.Errorf("status = 404, mux did not register /v1/embeddings")
	}
}

func TestBuildHandler_Healthz(t *testing.T) {
	cfg := testConfig("http://unused")
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

func TestBuildHandler_Metrics(t *testing.T) {
	cfg := testConfig("http://unused")
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if !strings.Contains(w.Body.String(), "gateway_sessions_active") {
		t.Error("metrics endpoint missing gateway_sessions_active")
	}
}

func TestBuildHandler_MetricsDisabledReturns404(t *testing.T) {
	cfg := testConfig("http://unused")
	cfg.Observability.MetricsEnabled = false
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when metrics_enabled=false", w.Code)
	}
}

func TestBuildHandler_UnauthorizedReturns401(t *testing.T) {
	cfg := testConfig("http://unused")
	handler, _, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	body := `{"model":"gpt-4o","messages":[]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	// 无 auth header
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestBuildReturnsResources(t *testing.T) {
	cfg := testConfig("http://unused")
	handler, res, err := Build(cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if handler == nil {
		t.Fatal("handler is nil")
	}
	if res.Store == nil {
		t.Error("Resources.Store is nil")
	}
	if res.Metrics == nil {
		t.Error("Resources.Metrics is nil")
	}
}

func TestStartCleanupLoopSyncsGaugePeriodically(t *testing.T) {
	store := session.NewStore()
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	// 绑定 2 个短 TTL session
	store.Bind("sess-1", "gpt-4o", "dep-1", 1*time.Millisecond)
	metrics.SessionsActive.Inc()
	store.Bind("sess-2", "gpt-4o", "dep-1", 1*time.Millisecond)
	metrics.SessionsActive.Inc()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 启动定期清理（间隔 10ms 方便测试）
	StartCleanupLoop(ctx, store, metrics, 10*time.Millisecond)

	// 等待足够时间让 session 过期 + 至少一次清理循环执行
	time.Sleep(50 * time.Millisecond)

	if v := testutil.ToFloat64(metrics.SessionsActive); v != 0 {
		t.Errorf("定期清理后 SessionsActive = %v, want 0", v)
	}

	// cancel 后 goroutine 应退出，不泄漏
	cancel()
	time.Sleep(20 * time.Millisecond)
}

func TestSyncSessionMetricsDecrementsOnCleanup(t *testing.T) {
	store := session.NewStore()
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	// 绑定 3 个 session，其中 2 个即将过期
	store.Bind("sess-1", "gpt-4o", "dep-1", 1*time.Millisecond)
	metrics.SessionsActive.Inc()
	store.Bind("sess-2", "gpt-4o", "dep-1", 1*time.Millisecond)
	metrics.SessionsActive.Inc()
	store.Bind("sess-3", "gpt-4o", "dep-1", 1*time.Hour)
	metrics.SessionsActive.Inc()

	if v := testutil.ToFloat64(metrics.SessionsActive); v != 3 {
		t.Fatalf("初始 SessionsActive = %v, want 3", v)
	}

	// 等待前两个过期
	time.Sleep(5 * time.Millisecond)

	// 调用 SyncSessionMetrics 后，gauge 应等于实际未过期 session 数
	SyncSessionMetrics(store, metrics)

	if v := testutil.ToFloat64(metrics.SessionsActive); v != 1 {
		t.Errorf("cleanup 后 SessionsActive = %v, want 1", v)
	}
}
