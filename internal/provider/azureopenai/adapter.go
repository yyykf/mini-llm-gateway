package azureopenai

import (
	"bufio"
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

// pathForFamily 把 endpoint family 映射到 Azure 统一 v1 路径。
func pathForFamily(family catalog.EndpointFamily) (string, error) {
	switch family {
	case catalog.EndpointChatCompletions:
		return "chat/completions", nil
	case catalog.EndpointEmbeddings:
		return "embeddings", nil
	default:
		return "", fmt.Errorf("azure_openai: 不支持的 endpoint family %q", family)
	}
}

// Execute 执行一次上游调用。
func (a *Adapter) Execute(ctx context.Context, dep catalog.Deployment, inv provider.Invocation) (*provider.Result, error) {
	// 按 endpoint family 选择上游 path
	path, err := pathForFamily(inv.Family)
	if err != nil {
		return nil, err
	}

	// 替换 body 中的 model 为 upstream_model
	body := replaceModel(inv.Body, dep.UpstreamModel)

	// 非流式请求使用 deployment 级别超时；流式请求不限超时（由客户端断开或上游结束控制）
	if !inv.Stream && dep.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dep.Timeout)
		defer cancel()
	}

	upstreamURL := BuildUpstreamURL(dep.BaseURL, path)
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

	// SSE 重试边界：仅成功状态进入流式分支。
	// 非 200（429/5xx）即使是 stream 请求也走 handleNonStream，让 body 完整可读，
	// 上层重试循环才能基于状态码切换 deployment。
	// 一旦进入 handleStream 并开始写出，调用方便不能再重试，否则会向客户端发送
	// 来自不同 deployment 的混合 chunk。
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
	result := &provider.Result{
		StatusCode: resp.StatusCode,
		Header:     resp.Header,
		Stream:     true,
		RetryAfter: retryAfter,
	}
	// 设置 closer，防止 StreamReader 未被调用时 resp.Body 泄漏
	result.SetCloser(resp.Body)

	// StreamReader 从 resp.Body 边读边写，每个 SSE 事件后 Flush。
	// 同时窥探最后一个带 usage 的 chunk，写入 result.Usage。
	result.StreamReader = func(w http.ResponseWriter) {
		defer resp.Body.Close()
		flusher, _ := w.(http.Flusher)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()
			if _, err := w.Write([]byte(line + "\n")); err != nil {
				return
			}

			// SSE 事件以空行分隔，遇到空行时 Flush
			if line == "" {
				if flusher != nil {
					flusher.Flush()
				}
				continue
			}

			// 窥探 usage（快速预检：大多数 delta chunk 不含 usage，跳过 Unmarshal）
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "data: ") {
				payload := trimmed[6:]
				if payload != "[DONE]" && strings.Contains(payload, "\"usage\"") {
					var chunk struct {
						Usage *provider.Usage `json:"usage"`
					}
					if json.Unmarshal([]byte(payload), &chunk) == nil && chunk.Usage != nil {
						result.Usage = chunk.Usage
					}
				}
			}
		}

		// 最终 Flush 确保所有数据送达
		if flusher != nil {
			flusher.Flush()
		}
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
