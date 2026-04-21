package azureopenai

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

// Adapter 是 Azure OpenAI 的 provider adapter。
type Adapter struct {
	client *http.Client
}

// NewAdapter 创建 Azure OpenAI adapter。
func NewAdapter(client *http.Client) *Adapter {
	return &Adapter{client: client}
}

// Kind 返回 provider 类型。
func (a *Adapter) Kind() catalog.ProviderKind {
	return catalog.ProviderAzureOpenAI
}

// BuildUpstreamURL 拼接上游 URL，归一化尾部斜杠。
func BuildUpstreamURL(baseURL, path string) string {
	base := strings.TrimRight(baseURL, "/")
	return base + "/" + path
}

// Execute 执行一次上游调用。
func (a *Adapter) Execute(ctx context.Context, dep catalog.Deployment, inv provider.Invocation) (*provider.Result, error) {
	// 替换 body 中的 model 为 upstream_model
	body := replaceModel(inv.Body, dep.UpstreamModel)

	upstreamURL := BuildUpstreamURL(dep.BaseURL, "chat/completions")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("构造上游请求: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+dep.APIKey)

	// 透传部分原始 header
	for _, h := range []string{"Accept", "X-Request-ID"} {
		if v := inv.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("上游请求失败: %w", err)
	}

	retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))

	if inv.Stream && resp.StatusCode == http.StatusOK {
		return a.handleStream(resp, retryAfter)
	}

	return a.handleNonStream(resp, retryAfter)
}

func (a *Adapter) handleNonStream(resp *http.Response, retryAfter int) (*provider.Result, error) {
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取上游响应: %w", err)
	}

	usage := extractUsageFromBody(body)

	return &provider.Result{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Body:       body,
		Stream:     false,
		Usage:      usage,
		RetryAfter: retryAfter,
	}, nil
}

func (a *Adapter) handleStream(resp *http.Response, retryAfter int) (*provider.Result, error) {
	// 先读取全部流数据，同时窥探 usage
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("读取流式响应: %w", err)
	}

	usage := peekStreamUsage(body)

	result := &provider.Result{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Stream:     true,
		Usage:      usage,
		RetryAfter: retryAfter,
		StreamReader: func(w http.ResponseWriter) {
			w.Write(body)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		},
	}

	return result, nil
}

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

func extractUsageFromBody(body []byte) *provider.Usage {
	var resp struct {
		Usage *provider.Usage `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil
	}
	return resp.Usage
}

// peekStreamUsage 从 SSE 流数据中窥探最后一个带 usage 的 chunk。
func peekStreamUsage(data []byte) *provider.Usage {
	var lastUsage *provider.Usage
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := line[6:]
		if payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Usage *provider.Usage `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err == nil && chunk.Usage != nil {
			lastUsage = chunk.Usage
		}
	}
	return lastUsage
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
