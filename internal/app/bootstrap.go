package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/auth"
	"github.com/yyykf/mini-llm-gateway/internal/catalog"
	"github.com/yyykf/mini-llm-gateway/internal/config"
	"github.com/yyykf/mini-llm-gateway/internal/ingress/cohere"
	"github.com/yyykf/mini-llm-gateway/internal/ingress/oai"
	"github.com/yyykf/mini-llm-gateway/internal/observe"
	"github.com/yyykf/mini-llm-gateway/internal/provider"
	"github.com/yyykf/mini-llm-gateway/internal/provider/azureopenai"
	"github.com/yyykf/mini-llm-gateway/internal/provider/jina"
	"github.com/yyykf/mini-llm-gateway/internal/routing"
	"github.com/yyykf/mini-llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Resources 持有 Build 创建的共享资源，供外部启动后台任务使用。
type Resources struct {
	Store   *session.Store
	Metrics *observe.Metrics
}

// Build 从配置构建完整的 HTTP handler，包括所有路由和中间件。
func Build(cfg *config.Config) (http.Handler, *Resources, error) {
	// 1. Auth
	keys := make([]auth.Key, len(cfg.Auth.Keys))
	for i, k := range cfg.Auth.Keys {
		allowed := make(map[string]struct{}, len(k.AllowModels))
		for _, m := range k.AllowModels {
			allowed[m] = struct{}{}
		}
		keys[i] = auth.Key{ID: k.ID, Value: k.Value, AllowedModels: allowed}
	}
	validator := auth.NewKeyValidator(keys)

	// 2. Catalog
	models := make([]catalog.Model, len(cfg.Models))
	for i, m := range cfg.Models {
		families := make([]catalog.EndpointFamily, len(m.EndpointFamilies))
		for j, f := range m.EndpointFamilies {
			families[j] = catalog.EndpointFamily(f)
		}
		models[i] = catalog.Model{
			Alias:              m.Alias,
			EndpointFamilies:   families,
			AllowedDeployments: m.AllowedDeployments,
			Routing: catalog.RoutingPolicy{
				Strategy:           m.Routing.Strategy,
				StickyHeader:       m.Routing.StickyHeader,
				FallbackToBodyHash: m.Routing.FallbackToBodyHash,
				SessionTTL:         m.Routing.SessionTTL,
			},
		}
	}

	deployments := make([]catalog.Deployment, len(cfg.Deployments))
	for i, d := range cfg.Deployments {
		deployments[i] = catalog.Deployment{
			ID:            d.ID,
			Provider:      catalog.ProviderKind(d.Provider),
			BaseURL:       d.BaseURL,
			UpstreamModel: d.UpstreamModel,
			APIKey:        d.APIKey,
			Weight:        d.Weight,
			Capabilities:  d.Capabilities,
			Cooldown:      d.Cooldown,
			MaxFails:      d.MaxFails,
			Timeout:       d.Timeout,
		}
	}

	registry := catalog.NewRegistry(models, deployments)

	// 3. Routing
	store := session.NewStore()
	cooldown := routing.NewCooldownTracker()
	selector := routing.NewSelector(store, cooldown)

	// 4. Provider adapter 注册表（http.Client 不设全局 Timeout，由每次请求的 context 控制）。
	//    chat / embeddings / rerank 三个 handler 共享同一份 map，按 deployment.Provider 查表。
	adapters := map[catalog.ProviderKind]provider.Adapter{
		catalog.ProviderAzureOpenAI: azureopenai.NewAdapter(&http.Client{}),
		catalog.ProviderJina:        jina.NewAdapter(&http.Client{}),
	}

	// 启动期校验：所有 deployment 的 provider 必须有对应 adapter 实现。
	// 把"配置写了未接入 provider"的失败时机从运行时 502 提前到启动失败，
	// 避免静默降级。错误信息显式包含 provider 名与 deployment ID，方便定位。
	for _, d := range deployments {
		if _, ok := adapters[d.Provider]; !ok {
			return nil, nil, fmt.Errorf("deployment %q 引用了未实现的 provider %q", d.ID, d.Provider)
		}
	}

	// 5. Metrics
	promRegistry := prometheus.NewRegistry()
	metrics := observe.NewMetrics(promRegistry)

	// 6. Body size
	maxBody, err := parseBodySize(cfg.Body.MaxSize)
	if err != nil {
		return nil, nil, fmt.Errorf("解析 body.max_size: %w", err)
	}

	// 7. Chat handler
	chatHandler := &oai.ChatHandler{
		Validator:   validator,
		Registry:    registry,
		Selector:    selector,
		Sessions:    store,
		Adapters:    adapters,
		Metrics:     metrics,
		MaxBodySize: maxBody,
		RetryConfig: oai.RetrySettings{
			MaxAttempts:   cfg.Retry.MaxAttempts,
			RetryStatuses: cfg.Retry.RetryStatuses,
		},
	}

	// 7b. Embeddings handler（不持有 Sessions：embeddings 无对话状态）
	embeddingsHandler := &oai.EmbeddingsHandler{
		Validator:   validator,
		Registry:    registry,
		Selector:    selector,
		Adapters:    adapters,
		Metrics:     metrics,
		MaxBodySize: maxBody,
		RetryConfig: oai.RetrySettings{
			MaxAttempts:   cfg.Retry.MaxAttempts,
			RetryStatuses: cfg.Retry.RetryStatuses,
		},
	}

	// 7c. Rerank handler（cohere ingress 形状；与 embeddings 同模式）
	rerankHandler := &cohere.RerankHandler{
		Validator:   validator,
		Registry:    registry,
		Selector:    selector,
		Adapters:    adapters,
		Metrics:     metrics,
		MaxBodySize: maxBody,
		RetryConfig: cohere.RetrySettings{
			MaxAttempts:   cfg.Retry.MaxAttempts,
			RetryStatuses: cfg.Retry.RetryStatuses,
		},
	}

	// 8. 中间件链
	requestIDHeader := cfg.Observability.RequestIDHeader
	if requestIDHeader == "" {
		requestIDHeader = "X-Request-ID"
	}

	wrap := func(h http.Handler) http.Handler {
		h = observe.RecoverMiddleware()(h)
		h = observe.RequestIDMiddleware(requestIDHeader)(h)
		return h
	}

	// 9. 路由
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.Handle("POST /v1/chat/completions", wrap(chatHandler))
	mux.Handle("POST /v1/embeddings", wrap(embeddingsHandler))
	mux.Handle("POST /v1/rerank", wrap(rerankHandler))

	if cfg.Observability.MetricsEnabled {
		metricsPath := cfg.Observability.MetricsPath
		if metricsPath == "" {
			metricsPath = "/metrics"
		}
		mux.Handle("GET "+metricsPath, promhttp.HandlerFor(promRegistry, promhttp.HandlerOpts{}))
	}

	return mux, &Resources{Store: store, Metrics: metrics}, nil
}

// StartForTest 启动一个最小 HTTP 服务，用于测试。
// 返回实际监听地址。ctx 取消时触发 graceful shutdown。
func StartForTest(ctx context.Context, listenAddr string) (string, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", fmt.Errorf("listen: %w", err)
	}

	srv := &http.Server{
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 300 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	go func() { _ = srv.Serve(ln) }()

	return ln.Addr().String(), nil
}

// parseBodySize 解析 "10MB" 格式的 body 大小。
func parseBodySize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 10 * 1024 * 1024, nil // 默认 10MB
	}

	s = strings.ToUpper(s)
	multiplier := int64(1)
	switch {
	case strings.HasSuffix(s, "GB"):
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "GB")
	case strings.HasSuffix(s, "MB"):
		multiplier = 1024 * 1024
		s = strings.TrimSuffix(s, "MB")
	case strings.HasSuffix(s, "KB"):
		multiplier = 1024
		s = strings.TrimSuffix(s, "KB")
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	}

	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("无效的大小值: %q", s)
	}
	return n * multiplier, nil
}

// SyncSessionMetrics 清理过期 session 并将 SessionsActive gauge 刷新为实际活跃数。
func SyncSessionMetrics(store *session.Store, metrics *observe.Metrics) {
	store.Cleanup()
	metrics.SessionsActive.Set(float64(store.ActiveCount()))
}

// StartCleanupLoop 启动后台 goroutine，定期清理过期 session 并同步 gauge。
func StartCleanupLoop(ctx context.Context, store *session.Store, metrics *observe.Metrics, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				SyncSessionMetrics(store, metrics)
			}
		}
	}()
}
