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

	"github.com/code4j-org/llm-gateway/internal/auth"
	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/observe"
	"github.com/code4j-org/llm-gateway/internal/provider/azureopenai"
	"github.com/code4j-org/llm-gateway/internal/routing"
	"github.com/code4j-org/llm-gateway/internal/session"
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
		Validator:   validator,
		Registry:    reg,
		Selector:    selector,
		Sessions:    store,
		Adapter:     adapter,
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
