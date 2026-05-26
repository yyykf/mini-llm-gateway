//go:build integration

package oai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/auth"
	"github.com/yyykf/mini-llm-gateway/internal/catalog"
	"github.com/yyykf/mini-llm-gateway/internal/observe"
	"github.com/yyykf/mini-llm-gateway/internal/provider"
	"github.com/yyykf/mini-llm-gateway/internal/provider/azureopenai"
	"github.com/yyykf/mini-llm-gateway/internal/routing"
	"github.com/yyykf/mini-llm-gateway/internal/session"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	envITBaseURL = "LLM_GATEWAY_IT_BASE_URL"
	envITAPIKey  = "LLM_GATEWAY_IT_API_KEY"
	envITModel   = "LLM_GATEWAY_IT_MODEL"
)

type liveIntegrationConfig struct {
	baseURL string
	apiKey  string
	model   string
}

func loadLiveIntegrationConfig(t *testing.T) liveIntegrationConfig {
	t.Helper()

	baseURL := strings.TrimSpace(os.Getenv(envITBaseURL))
	apiKey := strings.TrimSpace(os.Getenv(envITAPIKey))
	model := strings.TrimSpace(os.Getenv(envITModel))

	if baseURL == "" || apiKey == "" || model == "" {
		t.Skipf("缺少真实下游集成测试环境变量，需设置 %s, %s, %s", envITBaseURL, envITAPIKey, envITModel)
	}

	return liveIntegrationConfig{
		baseURL: normalizeLiveBaseURL(baseURL),
		apiKey:  apiKey,
		model:   model,
	}
}

// 用户给的通常是网关根地址，这里归一化成 adapter 需要的 /v1/ 基路径。
func normalizeLiveBaseURL(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	baseURL = strings.TrimRight(baseURL, "/")

	switch {
	case strings.HasSuffix(baseURL, "/v1"):
		return baseURL + "/"
	case strings.HasSuffix(baseURL, "/openai/v1"):
		return baseURL + "/"
	default:
		return baseURL + "/v1/"
	}
}

func setupLiveDownstreamHandler(t *testing.T, cfg liveIntegrationConfig) http.Handler {
	t.Helper()

	validator := auth.NewKeyValidator([]auth.Key{
		{
			ID:            "integration-client",
			Value:         "test-key",
			AllowedModels: map[string]struct{}{cfg.model: {}},
		},
	})

	reg := catalog.NewRegistry(
		[]catalog.Model{
			{
				Alias:              cfg.model,
				EndpointFamilies:   []catalog.EndpointFamily{catalog.EndpointChatCompletions},
				AllowedDeployments: []string{"live-dep"},
				Routing: catalog.RoutingPolicy{
					Strategy:     "weighted_round_robin",
					StickyHeader: "X-Session-ID",
					SessionTTL:   30 * time.Minute,
				},
			},
		},
		[]catalog.Deployment{
			{
				ID:            "live-dep",
				Provider:      catalog.ProviderAzureOpenAI,
				BaseURL:       cfg.baseURL,
				UpstreamModel: cfg.model,
				APIKey:        cfg.apiKey,
				Weight:        1,
				Capabilities:  []string{"chat_completions", "streaming"},
				Cooldown:      30 * time.Second,
				Timeout:       120 * time.Second,
			},
		},
	)

	store := session.NewStore()
	cooldown := routing.NewCooldownTracker()
	selector := routing.NewSelector(store, cooldown)
	adapter := azureopenai.NewAdapter(&http.Client{Timeout: 120 * time.Second})
	metrics := observe.NewMetrics(prometheus.NewRegistry())

	chatHandler := &ChatHandler{
		Validator: validator,
		Registry:  reg,
		Selector:  selector,
		Sessions:  store,
		Adapters: map[catalog.ProviderKind]provider.Adapter{
			catalog.ProviderAzureOpenAI: adapter,
		},
		Metrics:     metrics,
		MaxBodySize: 2 * 1024 * 1024,
		RetryConfig: RetrySettings{MaxAttempts: 1},
	}

	var h http.Handler = chatHandler
	h = observe.RecoverMiddleware()(h)
	h = observe.RequestIDMiddleware("X-Request-ID")(h)

	return h
}

func TestIntegration_LiveChatCompletion(t *testing.T) {
	cfg := loadLiveIntegrationConfig(t)
	handler := setupLiveDownstreamHandler(t, cfg)

	body := fmt.Sprintf(`{
		"model": %q,
		"messages": [{"role":"user","content":"请只回复 OK。"}]
	}`, cfg.model)

	w := doRequest(t, handler, body, "Bearer test-key", map[string]string{
		"X-Request-ID": "integration-live-chat",
	})

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	var resp struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Object  string `json:"object"`
		Choices []struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v, body: %s", err, w.Body.String())
	}

	if resp.ID == "" {
		t.Fatal("响应缺少 id")
	}
	if resp.Object != "chat.completion" {
		t.Fatalf("object = %q, want chat.completion", resp.Object)
	}
	if len(resp.Choices) == 0 {
		t.Fatal("响应缺少 choices")
	}
	if strings.TrimSpace(resp.Choices[0].Message.Content) == "" {
		t.Fatal("assistant content 为空")
	}
	if resp.Usage == nil || resp.Usage.TotalTokens <= 0 {
		t.Fatalf("usage 异常: %+v", resp.Usage)
	}
}

func TestIntegration_LiveStreaming(t *testing.T) {
	cfg := loadLiveIntegrationConfig(t)
	handler := setupLiveDownstreamHandler(t, cfg)

	body := fmt.Sprintf(`{
		"model": %q,
		"stream": true,
		"stream_options": {"include_usage": true},
		"messages": [{"role":"user","content":"请只回复 OK。"}]
	}`, cfg.model)

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("X-Request-ID", "integration-live-stream")

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200. body: %s", w.Code, w.Body.String())
	}

	contentType := w.Header().Get("Content-Type")
	if !strings.Contains(contentType, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", contentType)
	}

	streamBody := w.Body.String()
	if !strings.Contains(streamBody, "data: ") {
		t.Fatalf("流式响应缺少 SSE data chunk: %s", streamBody)
	}
	if !strings.Contains(streamBody, "[DONE]") {
		t.Fatalf("流式响应缺少 [DONE]: %s", streamBody)
	}
}

func TestIntegration_LiveReasoningTokensReflectEffort(t *testing.T) {
	cfg := loadLiveIntegrationConfig(t)
	handler := setupLiveDownstreamHandler(t, cfg)

	prompt := "一个袋子里有 8 个红球、5 个蓝球、3 个绿球。不放回连续抽两次，至少抽到一个蓝球的概率是多少？只给最终分数和一句话结论。"

	noEffortBody := fmt.Sprintf(`{
		"model": %q,
		"messages": [{"role":"user","content":%q}]
	}`, cfg.model, prompt)

	highEffortBody := fmt.Sprintf(`{
		"model": %q,
		"reasoning_effort": "high",
		"messages": [{"role":"user","content":%q}]
	}`, cfg.model, prompt)

	noEffortResp := doRequest(t, handler, noEffortBody, "Bearer test-key", map[string]string{
		"X-Request-ID": "integration-reasoning-no-effort",
	})
	if noEffortResp.Code != http.StatusOK {
		t.Fatalf("no-effort status = %d, want 200. body: %s", noEffortResp.Code, noEffortResp.Body.String())
	}

	highEffortResp := doRequest(t, handler, highEffortBody, "Bearer test-key", map[string]string{
		"X-Request-ID": "integration-reasoning-high-effort",
	})
	if highEffortResp.Code != http.StatusOK {
		t.Fatalf("high-effort status = %d, want 200. body: %s", highEffortResp.Code, highEffortResp.Body.String())
	}

	type reasoningUsageResponse struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			CompletionTokens        int `json:"completion_tokens"`
			CompletionTokensDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}

	var noEffort reasoningUsageResponse
	if err := json.Unmarshal(noEffortResp.Body.Bytes(), &noEffort); err != nil {
		t.Fatalf("解析 no-effort 响应失败: %v, body: %s", err, noEffortResp.Body.String())
	}

	var highEffort reasoningUsageResponse
	if err := json.Unmarshal(highEffortResp.Body.Bytes(), &highEffort); err != nil {
		t.Fatalf("解析 high-effort 响应失败: %v, body: %s", err, highEffortResp.Body.String())
	}

	t.Logf("no-effort reasoning_tokens=%d completion_tokens=%d content=%q",
		noEffort.Usage.CompletionTokensDetails.ReasoningTokens,
		noEffort.Usage.CompletionTokens,
		noEffort.Choices[0].Message.Content,
	)
	t.Logf("high-effort reasoning_tokens=%d completion_tokens=%d content=%q",
		highEffort.Usage.CompletionTokensDetails.ReasoningTokens,
		highEffort.Usage.CompletionTokens,
		highEffort.Choices[0].Message.Content,
	)

	if highEffort.Usage.CompletionTokensDetails.ReasoningTokens <= noEffort.Usage.CompletionTokensDetails.ReasoningTokens {
		t.Fatalf(
			"expected high effort to increase reasoning_tokens, got no-effort=%d high-effort=%d",
			noEffort.Usage.CompletionTokensDetails.ReasoningTokens,
			highEffort.Usage.CompletionTokensDetails.ReasoningTokens,
		)
	}
}
