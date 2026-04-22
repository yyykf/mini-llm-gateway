package oai

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/code4j-org/llm-gateway/internal/session"
	"github.com/code4j-org/llm-gateway/internal/shared/httpx"
)

// ChatHandler 处理 POST /v1/chat/completions。
type ChatHandler struct {
	Validator  *auth.KeyValidator
	Registry   *catalog.Registry
	Selector   *routing.Selector
	Sessions   *session.Store
	Adapter    provider.Adapter
	Metrics    *observe.Metrics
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
		var ae *auth.AuthError
		if auth.AsAuthError(err, &ae) {
			switch ae.Kind {
			case auth.ErrUnauthorized:
				httpx.WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", ae.Message)
			case auth.ErrModelForbidden:
				httpx.WriteOAIError(w, http.StatusForbidden, "model_not_allowed", ae.Message)
			}
			return
		}
		httpx.WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", "鉴权失败")
		return
	}

	// 3. 解析请求体
	parsed, err := ParseRequestBody(r.Body, h.MaxBodySize)
	if err != nil {
		if isBodyTooLarge(err) {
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

	// 5. 查找模型和 deployment
	model, err := h.Registry.GetModel(parsed.Model)
	if err != nil {
		httpx.WriteOAIError(w, http.StatusNotFound, "model_not_found", err.Error())
		return
	}

	deps, err := h.Registry.GetDeployments(model.AllowedDeployments)
	if err != nil {
		httpx.WriteOAIError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	// 6. 提取 session ID（优先 header，fallback body hash）
	sessionID := r.Header.Get(model.Routing.StickyHeader)
	if sessionID == "" && model.Routing.FallbackToBodyHash {
		sessionID = bodyHash(parsed.RawBody)
	}

	// 7. 路由选择 + 重试
	var excludeIDs []string
	maxAttempts := h.RetryConfig.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		target, err := h.Selector.Select(ctx, routing.SelectRequest{
			ModelAlias:    parsed.Model,
			Family:        catalog.EndpointChatCompletions,
			SessionID:     sessionID,
			StickyEnabled: sessionID != "",
			SessionTTL:    model.Routing.SessionTTL,
			ExcludeIDs:    excludeIDs,
		}, deps)
		if err != nil {
			httpx.WriteOAIError(w, http.StatusServiceUnavailable, "no_available_deployment", err.Error())
			return
		}

		inv := provider.Invocation{
			Family:     catalog.EndpointChatCompletions,
			Header:     r.Header,
			Body:       parsed.RawBody,
			Stream:     parsed.Stream,
			ModelAlias: parsed.Model,
		}

		result, execErr := h.Adapter.Execute(ctx, target.Deployment, inv)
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
		if attempt < maxAttempts && h.shouldRetry(result.StatusCode) {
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
			continue
		}

		// 成功或不可重试 -> 返回响应
		h.writeResult(w, r, result, caller, parsed, target, start)

		// 绑定 session
		if sessionID != "" && result.StatusCode == http.StatusOK {
			isNew := h.Sessions.Bind(sessionID, parsed.Model, target.Deployment.ID, model.Routing.SessionTTL)
			if isNew && h.Metrics != nil {
				h.Metrics.SessionsActive.Inc()
			}
		}
		return
	}

	httpx.WriteOAIError(w, http.StatusBadGateway, "upstream_error", "所有重试均失败")
}

func (h *ChatHandler) shouldRetry(statusCode int) bool {
	for _, s := range h.RetryConfig.RetryStatuses {
		if s == statusCode {
			return true
		}
	}
	return false
}

func (h *ChatHandler) writeResult(w http.ResponseWriter, r *http.Request, result *provider.Result, caller *auth.Caller, parsed *ParsedRequest, target *routing.SelectedTarget, start time.Time) {
	requestID := observe.GetRequestID(r.Context())

	// 写响应 header
	for k, vs := range result.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}

	// 写响应 body（流式时先 stream，usage 在 StreamReader 执行后才可用）
	if result.Stream && result.StreamReader != nil {
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(result.StatusCode)
		result.StreamReader(w)
	} else {
		w.WriteHeader(result.StatusCode)
		w.Write(result.Body)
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

func isBodyTooLarge(err error) bool {
	return err != nil && len(err.Error()) > 0 && bytes.Contains([]byte(err.Error()), []byte("body_too_large"))
}

// bodyHash 对请求体生成 SHA256 摘要前 16 字节的十六进制字符串，用作 fallback session ID。
func bodyHash(data []byte) string {
	h := sha256.Sum256(data)
	return "bh-" + hex.EncodeToString(h[:16])
}
