package catalog

import (
	"testing"
	"time"
)

func testRegistry() *Registry {
	models := []Model{
		{
			Alias:              "gpt-4o",
			EndpointFamilies:   []EndpointFamily{EndpointChatCompletions},
			AllowedDeployments: []string{"dep-east", "dep-west"},
			Routing: RoutingPolicy{
				Strategy:     "weighted_round_robin",
				StickyHeader: "X-Session-ID",
				SessionTTL:   30 * time.Minute,
			},
		},
		{
			Alias:              "gpt-4.1-nano",
			EndpointFamilies:   []EndpointFamily{EndpointChatCompletions},
			AllowedDeployments: []string{"dep-nano"},
			Routing: RoutingPolicy{
				Strategy: "weighted_round_robin",
			},
		},
		{
			Alias:              "text-embedding-ada-002",
			EndpointFamilies:   []EndpointFamily{EndpointEmbeddings},
			AllowedDeployments: []string{"dep-ada-east", "dep-ada-west"},
			Routing: RoutingPolicy{
				Strategy: "weighted_round_robin",
			},
		},
	}
	deployments := []Deployment{
		{
			ID:            "dep-east",
			Provider:      ProviderAzureOpenAI,
			BaseURL:       "https://eastus.openai.azure.com/openai/v1/",
			UpstreamModel: "gpt-4o-prod",
			APIKey:        "sk-east",
			Weight:        3,
			Capabilities:  []string{"chat_completions", "streaming"},
			Cooldown:      60 * time.Second,
			Timeout:       120 * time.Second,
		},
		{
			ID:            "dep-west",
			Provider:      ProviderAzureOpenAI,
			BaseURL:       "https://westus.openai.azure.com/openai/v1/",
			UpstreamModel: "gpt-4o-prod",
			APIKey:        "sk-west",
			Weight:        2,
			Capabilities:  []string{"chat_completions", "streaming"},
			Cooldown:      60 * time.Second,
			Timeout:       120 * time.Second,
		},
		{
			ID:            "dep-nano",
			Provider:      ProviderAzureOpenAI,
			BaseURL:       "https://eastus.openai.azure.com/openai/v1/",
			UpstreamModel: "gpt-4.1-nano-prod",
			APIKey:        "sk-nano",
			Weight:        1,
			Capabilities:  []string{"chat_completions"},
			Cooldown:      30 * time.Second,
			Timeout:       60 * time.Second,
		},
		{
			ID:            "dep-ada-east",
			Provider:      ProviderAzureOpenAI,
			BaseURL:       "https://eastus.openai.azure.com/openai/v1/",
			UpstreamModel: "ada002-prod",
			APIKey:        "sk-ada-east",
			Weight:        1,
			Capabilities:  []string{"embeddings"},
			Cooldown:      60 * time.Second,
			Timeout:       30 * time.Second,
		},
		{
			ID:            "dep-ada-west",
			Provider:      ProviderAzureOpenAI,
			BaseURL:       "https://westus.openai.azure.com/openai/v1/",
			UpstreamModel: "ada002-prod",
			APIKey:        "sk-ada-west",
			Weight:        1,
			Capabilities:  []string{"embeddings"},
			Cooldown:      60 * time.Second,
			Timeout:       30 * time.Second,
		},
	}
	return NewRegistry(models, deployments)
}

func TestGetModelByAlias(t *testing.T) {
	reg := testRegistry()

	m, err := reg.GetModel("gpt-4o")
	if err != nil {
		t.Fatalf("GetModel: %v", err)
	}
	if m.Alias != "gpt-4o" {
		t.Errorf("alias = %q, want gpt-4o", m.Alias)
	}
}

func TestGetModelNotFound(t *testing.T) {
	reg := testRegistry()

	_, err := reg.GetModel("nonexistent")
	if err == nil {
		t.Error("expected error for unknown model, got nil")
	}
}

func TestGetDeployments(t *testing.T) {
	reg := testRegistry()

	deps, err := reg.GetDeployments([]string{"dep-east", "dep-west"})
	if err != nil {
		t.Fatalf("GetDeployments: %v", err)
	}
	if len(deps) != 2 {
		t.Fatalf("len = %d, want 2", len(deps))
	}
}

func TestGetDeploymentsPartialNotFound(t *testing.T) {
	reg := testRegistry()

	_, err := reg.GetDeployments([]string{"dep-east", "nonexistent"})
	if err == nil {
		t.Error("expected error for unknown deployment, got nil")
	}
}

func TestGetRerankModelAndJinaDeployment(t *testing.T) {
	models := []Model{
		{
			Alias:              "jina-reranker-v2",
			EndpointFamilies:   []EndpointFamily{EndpointRerank},
			AllowedDeployments: []string{"jina-rerank-default"},
			Routing:            RoutingPolicy{Strategy: "weighted_round_robin"},
		},
	}
	deployments := []Deployment{
		{
			ID:            "jina-rerank-default",
			Provider:      ProviderJina,
			BaseURL:       "https://api.jina.ai/v1/",
			UpstreamModel: "jina-reranker-v2-base-multilingual",
			APIKey:        "sk-jina",
			Weight:        1,
			Capabilities:  []string{"rerank"},
			Cooldown:      60 * time.Second,
			Timeout:       30 * time.Second,
		},
	}
	reg := NewRegistry(models, deployments)

	m, err := reg.GetModel("jina-reranker-v2")
	if err != nil {
		t.Fatalf("GetModel: %v", err)
	}
	if len(m.EndpointFamilies) != 1 || m.EndpointFamilies[0] != EndpointRerank {
		t.Errorf("endpoint_families = %v, want [rerank]", m.EndpointFamilies)
	}

	deps, err := reg.GetDeployments(m.AllowedDeployments)
	if err != nil {
		t.Fatalf("GetDeployments: %v", err)
	}
	if len(deps) != 1 {
		t.Fatalf("len = %d, want 1", len(deps))
	}
	if deps[0].Provider != ProviderJina {
		t.Errorf("provider = %q, want %q", deps[0].Provider, ProviderJina)
	}
	hasRerank := false
	for _, c := range deps[0].Capabilities {
		if c == "rerank" {
			hasRerank = true
			break
		}
	}
	if !hasRerank {
		t.Errorf("deployment %q missing rerank capability", deps[0].ID)
	}
}

func TestGetEmbeddingsModelAndDeployments(t *testing.T) {
	reg := testRegistry()

	m, err := reg.GetModel("text-embedding-ada-002")
	if err != nil {
		t.Fatalf("GetModel: %v", err)
	}
	if len(m.EndpointFamilies) != 1 || m.EndpointFamilies[0] != EndpointEmbeddings {
		t.Errorf("endpoint_families = %v, want [embeddings]", m.EndpointFamilies)
	}

	deps, err := reg.GetDeployments(m.AllowedDeployments)
	if err != nil {
		t.Fatalf("GetDeployments: %v", err)
	}
	if len(deps) != 2 {
		t.Fatalf("len = %d, want 2", len(deps))
	}
	for _, d := range deps {
		hasEmbeddings := false
		for _, c := range d.Capabilities {
			if c == "embeddings" {
				hasEmbeddings = true
				break
			}
		}
		if !hasEmbeddings {
			t.Errorf("deployment %q missing embeddings capability", d.ID)
		}
	}
}
