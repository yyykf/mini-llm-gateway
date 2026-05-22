package oai

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/code4j-org/llm-gateway/internal/auth"
	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/observe"
	"github.com/code4j-org/llm-gateway/internal/provider"
	"github.com/code4j-org/llm-gateway/internal/routing"
	"github.com/code4j-org/llm-gateway/internal/shared/httpx"
)

// EmbeddingsHandler 处理 POST /v1/embeddings。
//
// 与 ChatHandler 的差异：
//   - 不注入 Sessions：embeddings 没有对话状态，不参与 sticky session
//   - 不进入流式分支：响应一律为完整 JSON
//   - 不读取 sticky header / 不做 body hash
type EmbeddingsHandler struct {
	Validator   *auth.KeyValidator
	Registry    *catalog.Registry
	Selector    *routing.Selector
	Adapters    map[catalog.ProviderKind]provider.Adapter
	Metrics     *observe.Metrics
	MaxBodySize int64
	RetryConfig RetrySettings
}

func (h *EmbeddingsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	start := time.Now()
	requestID := observe.GetRequestID(ctx)

	// 1. Content-Type 校验
	if err := ValidateContentType(r.Header.Get("Content-Type")); err != nil {
		httpx.WriteOAIError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", err.Error())
		return
	}

	// 2. 鉴权
	caller, err := h.Validator.Validate(ctx, r.Header.Get("Authorization"))
	if err != nil {
		writeAuthError(w, err)
		return
	}

	// 3. 解析请求体
	parsed, err := ParseEmbeddingsBody(r.Body, h.MaxBodySize)
	if err != nil {
		if errors.Is(err, ErrBodyTooLarge) {
			httpx.WriteOAIError(w, http.StatusRequestEntityTooLarge, "body_too_large", err.Error())
		} else {
			httpx.WriteOAIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		}
		return
	}

	// 4. 模型授权
	if !caller.CanAccess(parsed.Model) {
		httpx.WriteOAIError(w, http.StatusForbidden, "model_not_allowed",
			fmt.Sprintf("key %q 无权访问模型 %q", caller.KeyID, parsed.Model))
		return
	}

	// 5. 查找模型并校验 endpoint family
	model, err := h.Registry.GetModel(parsed.Model)
	if err != nil {
		httpx.WriteOAIError(w, http.StatusNotFound, "model_not_found", err.Error())
		return
	}
	if !modelSupportsFamily(model, catalog.EndpointEmbeddings) {
		httpx.WriteOAIError(w, http.StatusNotFound, "model_not_found",
			fmt.Sprintf("模型 %q 不支持 embeddings", parsed.Model))
		return
	}

	// 6. 加载并筛选具备 embeddings capability 的 deployment
	allDeps, err := h.Registry.GetDeployments(model.AllowedDeployments)
	if err != nil {
		httpx.WriteOAIError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	deps := filterByCapability(allDeps, string(catalog.EndpointEmbeddings))
	if len(deps) == 0 {
		httpx.WriteOAIError(w, http.StatusServiceUnavailable, "no_available_deployment",
			fmt.Sprintf("模型 %q 无可用的 embeddings deployment", parsed.Model))
		return
	}

	// 7. 路由选择 + 重试
	var excludeIDs []string
	maxAttempts := h.RetryConfig.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}

	inv := provider.Invocation{
		Family:     catalog.EndpointEmbeddings,
		Header:     r.Header,
		Body:       parsed.RawBody,
		Stream:     false,
		ModelAlias: parsed.Model,
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		target, err := h.Selector.Select(ctx, routing.SelectRequest{
			ModelAlias: parsed.Model,
			ExcludeIDs: excludeIDs,
		}, deps)
		if err != nil {
			httpx.WriteOAIError(w, http.StatusServiceUnavailable, "no_available_deployment", err.Error())
			return
		}

		adapter, ok := h.Adapters[target.Deployment.Provider]
		if !ok {
			slog.ErrorContext(ctx, "adapter 缺失",
				"request_id", requestID,
				"deployment", target.Deployment.ID,
				"provider", string(target.Deployment.Provider),
			)
			httpx.WriteOAIError(w, http.StatusBadGateway, "upstream_error",
				fmt.Sprintf("provider %q 未装配", target.Deployment.Provider))
			return
		}

		result, execErr := adapter.Execute(ctx, target.Deployment, inv)
		if execErr != nil {
			slog.ErrorContext(ctx, "上游调用失败",
				"request_id", requestID,
				"deployment", target.Deployment.ID,
				"attempt", attempt,
				"error", execErr,
			)
			h.Selector.ReportFailure(ctx, *target, 0, 0)
			excludeIDs = append(excludeIDs, target.Deployment.ID)
			continue
		}

		// 判断是否需要重试
		if attempt < maxAttempts && shouldRetry(result.StatusCode, h.RetryConfig.RetryStatuses) {
			slog.WarnContext(ctx, "上游可重试错误",
				"request_id", requestID,
				"deployment", target.Deployment.ID,
				"status", result.StatusCode,
				"attempt", attempt,
			)

			retryAfterDur := time.Duration(result.RetryAfter) * time.Second
			h.Selector.ReportFailure(ctx, *target, result.StatusCode, retryAfterDur)

			if h.Metrics != nil {
				reason := "status_" + strconv.Itoa(result.StatusCode)
				h.Metrics.RetryTotal.WithLabelValues(target.Deployment.ID, reason).Inc()
			}

			excludeIDs = append(excludeIDs, target.Deployment.ID)
			result.Close()
			continue
		}

		// 成功或不可重试 -> 返回响应
		h.writeResult(w, r, result, caller, parsed, target, start)
		return
	}

	httpx.WriteOAIError(w, http.StatusBadGateway, "upstream_error", "所有重试均失败")
}

func (h *EmbeddingsHandler) writeResult(w http.ResponseWriter, r *http.Request, result *provider.Result, caller *auth.Caller, parsed *ParsedEmbeddingsRequest, target *routing.SelectedTarget, start time.Time) {
	requestID := observe.GetRequestID(r.Context())

	for _, k := range allowedResponseHeaders {
		if vs := result.Header.Values(k); len(vs) > 0 {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
	}

	w.WriteHeader(result.StatusCode)
	_, _ = w.Write(result.Body)

	if h.Metrics != nil {
		status := strconv.Itoa(result.StatusCode)
		h.Metrics.RequestsTotal.WithLabelValues(parsed.Model, caller.KeyID, status).Inc()
		h.Metrics.RequestDuration.WithLabelValues(parsed.Model, caller.KeyID).Observe(time.Since(start).Seconds())

		if result.Usage != nil {
			h.Metrics.TokensPrompt.WithLabelValues(parsed.Model, target.Deployment.ID).Add(float64(result.Usage.PromptTokens))
		}
	}

	slog.InfoContext(r.Context(), "请求完成",
		"request_id", requestID,
		"caller_id", caller.KeyID,
		"model_alias", parsed.Model,
		"deployment_id", target.Deployment.ID,
		"family", string(catalog.EndpointEmbeddings),
		"status_code", result.StatusCode,
		"latency_ms", time.Since(start).Milliseconds(),
	)
}

// modelSupportsFamily 校验模型是否声明了指定的 endpoint family。
func modelSupportsFamily(m *catalog.Model, family catalog.EndpointFamily) bool {
	for _, f := range m.EndpointFamilies {
		if f == family {
			return true
		}
	}
	return false
}

// filterByCapability 过滤出 capabilities 中声明了 capability 的 deployment。
func filterByCapability(deps []catalog.Deployment, capability string) []catalog.Deployment {
	out := make([]catalog.Deployment, 0, len(deps))
	for _, d := range deps {
		for _, c := range d.Capabilities {
			if c == capability {
				out = append(out, d)
				break
			}
		}
	}
	return out
}
