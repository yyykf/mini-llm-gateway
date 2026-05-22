package cohere

import (
	"net/http"

	"github.com/code4j-org/llm-gateway/internal/auth"
	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/shared/httpx"
)

// allowedResponseHeaders 是允许透传给客户端的上游响应 header 白名单。
// 过滤掉 hop-by-hop header；与 oai 包独立维护，避免跨包耦合。
var allowedResponseHeaders = []string{
	"Content-Type",
	"X-Request-ID",
	"Retry-After",
}

// writeAuthError 把 auth.Validate 返回的错误映射成 OpenAI 风格的错误响应。
// rerank 错误体沿用 {error:{code,message}} 形状，与 chat/embeddings 一致。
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
