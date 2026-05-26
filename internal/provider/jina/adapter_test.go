package jina

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yyykf/mini-llm-gateway/internal/catalog"
	"github.com/yyykf/mini-llm-gateway/internal/provider"
)

func mustWrite(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func TestKindReportsJina(t *testing.T) {
	a := NewAdapter(&http.Client{})
	if a.Kind() != catalog.ProviderJina {
		t.Errorf("Kind() = %q, want %q", a.Kind(), catalog.ProviderJina)
	}
}

func TestRerankHappyPathHitsRerankPathAndReplacesModel(t *testing.T) {
	var capturedPath, capturedAuth, capturedContentType string
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		capturedContentType = r.Header.Get("Content-Type")
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		mustWrite(t, w, `{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":42}}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		ID:            "jina-rerank-default",
		Provider:      catalog.ProviderJina,
		BaseURL:       upstream.URL + "/v1/",
		UpstreamModel: "jina-reranker-v2-base-multilingual",
		APIKey:        "jina-key-xxx",
	}
	inv := provider.Invocation{
		Family:     catalog.EndpointRerank,
		Header:     http.Header{},
		Body:       []byte(`{"model":"jina-reranker-v2","query":"q","documents":["d1","d2"],"top_n":2}`),
		ModelAlias: "jina-reranker-v2",
	}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", result.StatusCode)
	}
	if !strings.HasSuffix(capturedPath, "/rerank") {
		t.Errorf("path = %s, want suffix /rerank", capturedPath)
	}
	if capturedAuth != "Bearer jina-key-xxx" {
		t.Errorf("auth = %q, want Bearer jina-key-xxx", capturedAuth)
	}
	if capturedContentType != "application/json" {
		t.Errorf("content-type = %q, want application/json", capturedContentType)
	}
	var sent map[string]interface{}
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	if sent["model"] != "jina-reranker-v2-base-multilingual" {
		t.Errorf("upstream model = %v, want jina-reranker-v2-base-multilingual", sent["model"])
	}
	if sent["query"] != "q" {
		t.Errorf("query field lost: %v", sent["query"])
	}
	if result.Usage == nil {
		t.Fatal("usage is nil")
	}
	if result.Usage.PromptTokens != 42 || result.Usage.TotalTokens != 42 {
		t.Errorf("usage = %+v, want prompt=42 total=42", result.Usage)
	}
	if result.Usage.CompletionTokens != 0 {
		t.Errorf("completion = %d, want 0 for rerank", result.Usage.CompletionTokens)
	}
}

func TestRerankRetryAfterParsedFromHeader(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		mustWrite(t, w, `{"error":{"message":"rate limited"}}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{
		BaseURL: upstream.URL + "/v1/", UpstreamModel: "m", APIKey: "k",
	}
	inv := provider.Invocation{Family: catalog.EndpointRerank, Body: []byte(`{"model":"a"}`)}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", result.StatusCode)
	}
	if result.RetryAfter != 60 {
		t.Errorf("retry-after = %d, want 60", result.RetryAfter)
	}
}

func TestRerankRetryAfterNonNumericReturnsZero(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "Wed, 21 Oct 2026 07:28:00 GMT")
		w.WriteHeader(http.StatusTooManyRequests)
		mustWrite(t, w, `{}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{BaseURL: upstream.URL + "/v1/", UpstreamModel: "m", APIKey: "k"}
	inv := provider.Invocation{Family: catalog.EndpointRerank, Body: []byte(`{"model":"a"}`)}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.RetryAfter != 0 {
		t.Errorf("retry-after = %d, want 0 for non-numeric header", result.RetryAfter)
	}
}

func TestRerankPassesThroughInvalidJSONBody(t *testing.T) {
	var capturedBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusBadRequest)
		mustWrite(t, w, `{"error":"bad json"}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{BaseURL: upstream.URL + "/v1/", UpstreamModel: "m", APIKey: "k"}
	rawBody := []byte(`not-a-json-body`)
	inv := provider.Invocation{Family: catalog.EndpointRerank, Body: rawBody}

	result, err := a.Execute(context.Background(), dep, inv)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 from upstream", result.StatusCode)
	}
	if string(capturedBody) != string(rawBody) {
		t.Errorf("upstream body = %q, want passthrough %q", capturedBody, rawBody)
	}
}

func TestRerankUnknownFamilyDoesNotHitUpstream(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 5 * time.Second})
	dep := catalog.Deployment{BaseURL: upstream.URL + "/v1/", UpstreamModel: "m", APIKey: "k"}
	inv := provider.Invocation{Family: catalog.EndpointChatCompletions, Body: []byte(`{"model":"a"}`)}

	_, err := a.Execute(context.Background(), dep, inv)
	if err == nil {
		t.Fatal("expected error for non-rerank family")
	}
	if called {
		t.Error("upstream should not be called for non-rerank family")
	}
}

func TestRerankContextTimeoutReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		mustWrite(t, w, `{}`)
	}))
	defer upstream.Close()

	a := NewAdapter(&http.Client{Timeout: 1 * time.Second})
	dep := catalog.Deployment{BaseURL: upstream.URL + "/v1/", UpstreamModel: "m", APIKey: "k", Timeout: 20 * time.Millisecond}
	inv := provider.Invocation{Family: catalog.EndpointRerank, Body: []byte(`{"model":"a"}`)}

	_, err := a.Execute(context.Background(), dep, inv)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}
