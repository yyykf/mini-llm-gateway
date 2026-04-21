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
