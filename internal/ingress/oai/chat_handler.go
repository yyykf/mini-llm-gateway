package oai

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/auth"
	"github.com/yyykf/mini-llm-gateway/internal/catalog"
	"github.com/yyykf/mini-llm-gateway/internal/observe"
	"github.com/yyykf/mini-llm-gateway/internal/provider"
	"github.com/yyykf/mini-llm-gateway/internal/routing"
	"github.com/yyykf/mini-llm-gateway/internal/session"
	"github.com/yyykf/mini-llm-gateway/internal/shared/httpx"
)

// allowedResponseHeaders 是允许透传给客户端的上游响应 header 白名单。
// 过滤掉 hop-by-hop header 和可能泄漏上游基础设施信息的 header。
var allowedResponseHeaders = []string{
	"Content-Type",
	"X-Request-ID",
	"Retry-After",
	"Openai-Model",
	"Openai-Processing-Ms",
	"Openai-Version",
	"X-Ratelimit-Limit-Requests",
	"X-Ratelimit-Limit-Tokens",
	"X-Ratelimit-Remaining-Requests",
	"X-Ratelimit-Remaining-Tokens",
	"X-Ratelimit-Reset-Requests",
	"X-Ratelimit-Reset-Tokens",
}

// ChatHandler 处理 POST /v1/chat/completions。
//
// Adapters 是按 ProviderKind 分发的 adapter 注册表；handler 每次请求按
// `target.Deployment.Provider` 查表。装配期 bootstrap 校验所有 deployment 的
// provider 都已注册，map 缺失对应实现在运行时只作为最后一道防御。
type ChatHandler struct {
	Validator   *auth.KeyValidator
	Registry    *catalog.Registry
	Selector    *routing.Selector
	Sessions    *session.Store
	Adapters    map[catalog.ProviderKind]provider.Adapter
	Metrics     *observe.Metrics
	MaxBodySize int64
	RetryConfig RetrySettings
}

// RetrySettings 重试配置。
type RetrySettings struct {
	MaxAttempts   int
	RetryStatuses []int
}

func (h *ChatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	parsed, err := ParseRequestBody(r.Body, h.MaxBodySize)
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
	if !modelSupportsFamily(model, catalog.EndpointChatCompletions) {
		httpx.WriteOAIError(w, http.StatusNotFound, "model_not_found",
			fmt.Sprintf("模型 %q 不支持 chat_completions", parsed.Model))
		return
	}

	// 6. 加载并筛选具备 chat_completions capability 的 deployment
	allDeps, err := h.Registry.GetDeployments(model.AllowedDeployments)
	if err != nil {
		httpx.WriteOAIError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	deps := filterByCapability(allDeps, string(catalog.EndpointChatCompletions))
	if len(deps) == 0 {
		httpx.WriteOAIError(w, http.StatusServiceUnavailable, "no_available_deployment",
			fmt.Sprintf("模型 %q 无可用的 chat_completions deployment", parsed.Model))
		return
	}

	// 7. 提取 session ID（优先 header，fallback body hash）
	sessionID := r.Header.Get(model.Routing.StickyHeader)
	if sessionID == "" && model.Routing.FallbackToBodyHash {
		sessionID = bodyHash(parsed.RawBody)
	}

	// 8. 路由选择 + 重试
	var excludeIDs []string
	maxAttempts := h.RetryConfig.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}

	inv := provider.Invocation{
		Family:     catalog.EndpointChatCompletions,
		Header:     r.Header,
		Body:       parsed.RawBody,
		Stream:     parsed.Stream,
		ModelAlias: parsed.Model,
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		target, err := h.Selector.Select(ctx, routing.SelectRequest{
			ModelAlias: parsed.Model,
			SessionID:  sessionID,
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
			// 网络/传输错误也需要触发冷却，避免后续请求反复命中故障节点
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

			// 触发冷却，取 max(config, retry-after)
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

		// 绑定 session（指标由后台 cleanup loop 通过 Set 统一更新）
		if sessionID != "" && result.StatusCode == http.StatusOK {
			h.Sessions.Bind(sessionID, parsed.Model, target.Deployment.ID, model.Routing.SessionTTL)
		}
		return
	}

	httpx.WriteOAIError(w, http.StatusBadGateway, "upstream_error", "所有重试均失败")
}

func (h *ChatHandler) writeResult(w http.ResponseWriter, r *http.Request, result *provider.Result, caller *auth.Caller, parsed *ParsedRequest, target *routing.SelectedTarget, start time.Time) {
	requestID := observe.GetRequestID(r.Context())

	// 写响应 header（白名单透传，过滤 hop-by-hop 和内部 header）
	for _, k := range allowedResponseHeaders {
		if vs := result.Header.Values(k); len(vs) > 0 {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
	}

	// 写响应 body（流式时先 stream，usage 在 StreamReader 执行后才可用）
	if result.Stream && result.StreamReader != nil {
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(result.StatusCode)
		result.StreamReader(w)
	} else {
		w.WriteHeader(result.StatusCode)
		_, _ = w.Write(result.Body)
	}

	// 记录指标（放在 stream 之后，确保 usage 已被窥探到）
	if h.Metrics != nil {
		status := strconv.Itoa(result.StatusCode)
		h.Metrics.RequestsTotal.WithLabelValues(parsed.Model, caller.KeyID, status).Inc()
		h.Metrics.RequestDuration.WithLabelValues(parsed.Model, caller.KeyID).Observe(time.Since(start).Seconds())

		if result.Usage != nil {
			h.Metrics.TokensPrompt.WithLabelValues(parsed.Model, target.Deployment.ID).Add(float64(result.Usage.PromptTokens))
			h.Metrics.TokensCompletion.WithLabelValues(parsed.Model, target.Deployment.ID).Add(float64(result.Usage.CompletionTokens))
		}
	}

	// 记录日志
	slog.InfoContext(r.Context(), "请求完成",
		"request_id", requestID,
		"caller_id", caller.KeyID,
		"model_alias", parsed.Model,
		"deployment_id", target.Deployment.ID,
		"stream", parsed.Stream,
		"status_code", result.StatusCode,
		"latency_ms", time.Since(start).Milliseconds(),
	)
}

// bodyHash 对请求体生成 SHA256 摘要前 16 字节的十六进制字符串，用作 fallback session ID。
func bodyHash(data []byte) string {
	h := sha256.Sum256(data)
	return "bh-" + hex.EncodeToString(h[:16])
}
