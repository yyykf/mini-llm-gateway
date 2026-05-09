package oai

import (
	"net/http"

	"github.com/code4j-org/llm-gateway/internal/auth"
	"github.com/code4j-org/llm-gateway/internal/shared/httpx"
)

// writeAuthError 把 auth.Validate 返回的错误映射成 OpenAI 兼容的错误响应。
// 未识别的错误统一作为 401 invalid_api_key 返回，避免向客户端泄漏内部信息。
func writeAuthError(w http.ResponseWriter, err error) {
	var ae *auth.AuthError
	if auth.AsAuthError(err, &ae) {
		switch ae.Kind {
		case auth.ErrUnauthorized:
			httpx.WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", ae.Message)
		case auth.ErrModelForbidden:
			httpx.WriteOAIError(w, http.StatusForbidden, "model_not_allowed", ae.Message)
		default:
			// 兜底：新增 Kind 时确保仍写出响应，避免 200 空 body。
			httpx.WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", "鉴权失败")
		}
		return
	}
	httpx.WriteOAIError(w, http.StatusUnauthorized, "invalid_api_key", "鉴权失败")
}

// shouldRetry 判断 status 是否在可重试集合中。
func shouldRetry(status int, retryStatuses []int) bool {
	for _, s := range retryStatuses {
		if s == status {
			return true
		}
	}
	return false
}
