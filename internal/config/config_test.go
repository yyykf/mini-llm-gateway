package config

import (
	"os"
	"path/filepath"
	"testing"
)

// 最小有效配置
const minimalValidYAML = `
server:
  listen: ":8080"

auth:
  keys:
    - id: app-a
      value: "test-key-123"
      allow_models: ["gpt-4o"]

models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["dep-1"]
    routing:
      strategy: weighted_round_robin

deployments:
  - id: dep-1
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "sk-test"
    weight: 3
    capabilities: ["chat_completions", "streaming"]
    cooldown: 60s
    timeout: 120s
`

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatalf("write temp: %v", err)
	}
	return p
}

func TestLoadValidConfig(t *testing.T) {
	path := writeTemp(t, minimalValidYAML)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.Listen != ":8080" {
		t.Errorf("listen = %q, want :8080", cfg.Server.Listen)
	}
	if len(cfg.Auth.Keys) != 1 {
		t.Fatalf("keys len = %d, want 1", len(cfg.Auth.Keys))
	}
	if cfg.Auth.Keys[0].ID != "app-a" {
		t.Errorf("key id = %q, want app-a", cfg.Auth.Keys[0].ID)
	}
	if len(cfg.Models) != 1 {
		t.Fatalf("models len = %d, want 1", len(cfg.Models))
	}
	if cfg.Models[0].Alias != "gpt-4o" {
		t.Errorf("model alias = %q, want gpt-4o", cfg.Models[0].Alias)
	}
	if len(cfg.Deployments) != 1 {
		t.Fatalf("deployments len = %d, want 1", len(cfg.Deployments))
	}
	if cfg.Deployments[0].ID != "dep-1" {
		t.Errorf("deployment id = %q, want dep-1", cfg.Deployments[0].ID)
	}
	if cfg.Deployments[0].Weight != 3 {
		t.Errorf("weight = %d, want 3", cfg.Deployments[0].Weight)
	}
}

func TestLoadExpandsEnvVars(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
auth:
  keys:
    - id: app-a
      value: "${TEST_GW_KEY}"
      allow_models: ["gpt-4o"]
models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["dep-1"]
    routing:
      strategy: weighted_round_robin
deployments:
  - id: dep-1
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "${TEST_AZURE_KEY}"
    weight: 1
    capabilities: ["chat_completions"]
    cooldown: 30s
    timeout: 60s
`
	t.Setenv("TEST_GW_KEY", "expanded-key-value")
	t.Setenv("TEST_AZURE_KEY", "expanded-azure-key")

	path := writeTemp(t, yaml)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Auth.Keys[0].Value != "expanded-key-value" {
		t.Errorf("key value = %q, want expanded-key-value", cfg.Auth.Keys[0].Value)
	}
	if cfg.Deployments[0].APIKey != "expanded-azure-key" {
		t.Errorf("api_key = %q, want expanded-azure-key", cfg.Deployments[0].APIKey)
	}
}

func TestLoadFailsOnMissingFile(t *testing.T) {
	_, err := Load("/nonexistent/config.yaml")
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}

func TestLoadFailsOnZeroWeight(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
auth:
  keys:
    - id: app-a
      value: "key"
      allow_models: ["gpt-4o"]
models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["dep-1"]
    routing:
      strategy: weighted_round_robin
deployments:
  - id: dep-1
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "sk-test"
    weight: 0
    capabilities: ["chat_completions"]
    cooldown: 30s
    timeout: 60s
`
	path := writeTemp(t, yaml)
	_, err := Load(path)
	if err == nil {
		t.Error("expected error for weight=0, got nil")
	}
}

func TestLoadFailsOnEmptyBaseURL(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
auth:
  keys:
    - id: app-a
      value: "key"
      allow_models: ["gpt-4o"]
models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["dep-1"]
    routing:
      strategy: weighted_round_robin
deployments:
  - id: dep-1
    provider: azure_openai
    base_url: ""
    upstream_model: "gpt-4o-prod"
    api_key: "sk-test"
    weight: 1
    capabilities: ["chat_completions"]
    cooldown: 30s
    timeout: 60s
`
	path := writeTemp(t, yaml)
	_, err := Load(path)
	if err == nil {
		t.Error("expected error for empty base_url, got nil")
	}
}

func TestLoadFailsOnMissingAuthKeys(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
auth:
  keys: []
models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["dep-1"]
    routing:
      strategy: weighted_round_robin
deployments:
  - id: dep-1
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "sk-test"
    weight: 1
    capabilities: ["chat_completions"]
    cooldown: 30s
    timeout: 60s
`
	path := writeTemp(t, yaml)
	_, err := Load(path)
	if err == nil {
		t.Error("expected error for empty auth keys, got nil")
	}
}
