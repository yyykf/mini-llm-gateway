package jina

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/provider"
)

// Adapter 是 Jina 的 provider adapter。
//
// 首发只承载 rerank family。其他 family 在 pathForFamily 处直接拒绝，
// 避免错配 deployment 把无关请求打到 Jina。
type Adapter struct {
	client *http.Client
}

// NewAdapter 创建 Jina adapter。
func NewAdapter(client *http.Client) *Adapter {
	return &Adapter{client: client}
}

// Kind 返回 provider 类型。
func (a *Adapter) Kind() catalog.ProviderKind {
	return catalog.ProviderJina
}

// buildUpstreamURL 拼接上游 URL，归一化尾部斜杠。
func buildUpstreamURL(baseURL, path string) string {
	base := strings.TrimRight(baseURL, "/")
	return base + "/" + path
}

// pathForFamily 把 endpoint family 映射到 Jina 路径。
// Jina 首发只支持 rerank；其他 family 返回错误，保证 provider 边界纯净。
func pathForFamily(family catalog.EndpointFamily) (string, error) {
	switch family {
	case catalog.EndpointRerank:
		return "rerank", nil
	default:
		return "", fmt.Errorf("jina: 不支持的 endpoint family %q", family)
	}
}

// Execute 执行一次上游调用。Jina rerank 不存在流式分支。
func (a *Adapter) Execute(ctx context.Context, dep catalog.Deployment, inv provider.Invocation) (*provider.Result, error) {
	path, err := pathForFamily(inv.Family)
	if err != nil {
		return nil, err
	}

	body := replaceModel(inv.Body, dep.UpstreamModel)

	if dep.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dep.Timeout)
		defer cancel()
	}

	upstreamURL := buildUpstreamURL(dep.BaseURL, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("构造上游请求: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+dep.APIKey)

	// 透传少量与可观测性相关的 header
	for _, h := range []string{"Accept", "X-Request-ID"} {
		if v := inv.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("上游请求失败: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取上游响应: %w", err)
	}

	return &provider.Result{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Body:       respBody,
		Stream:     false,
		Usage:      extractUsageFromBody(respBody),
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
	}, nil
}

// replaceModel 把 body 中 model 字段替换为 upstreamModel；body 非 JSON 时原样透传。
func replaceModel(body []byte, upstreamModel string) []byte {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return body
	}
	modelBytes, _ := json.Marshal(upstreamModel)
	m["model"] = modelBytes
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// extractUsageFromBody 解析 Jina rerank 响应中的 usage。
// Jina 仅返回 usage.total_tokens；把 total 同时映射到 PromptTokens 与 TotalTokens，
// 让 TokensPrompt 指标在 rerank 维度有数可看；rerank 没有 completion 概念，置 0。
func extractUsageFromBody(body []byte) *provider.Usage {
	var resp struct {
		Usage *struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Usage == nil {
		return nil
	}
	return &provider.Usage{
		PromptTokens:     resp.Usage.TotalTokens,
		CompletionTokens: 0,
		TotalTokens:      resp.Usage.TotalTokens,
	}
}

func parseRetryAfter(value string) int {
	if value == "" {
		return 0
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return n
}
