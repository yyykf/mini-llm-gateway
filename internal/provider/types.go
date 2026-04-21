package provider

import (
	"context"
	"net/http"

	"github.com/code4j-org/llm-gateway/internal/catalog"
)

// Invocation 描述一次对上游的调用。
type Invocation struct {
	Family     catalog.EndpointFamily
	Header     http.Header
	Body       []byte
	Stream     bool
	ModelAlias string
}

// Result 上游返回结果。
type Result struct {
	StatusCode   int
	Header       http.Header
	Body         []byte   // 非流式时为完整 body
	Stream       bool     // 是否为流式响应
	StreamReader func(w http.ResponseWriter) // 流式时由调用方传入 writer
	Usage        *Usage
	RetryAfter   int // 秒，从 Retry-After header 解析
}

// Usage token 统计。
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	CachedTokens     int `json:"cached_tokens"`
}

// Adapter 上游 provider 适配器接口。
type Adapter interface {
	Kind() catalog.ProviderKind
	Execute(ctx context.Context, dep catalog.Deployment, inv Invocation) (*Result, error)
}
