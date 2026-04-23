package config

import (
	"fmt"
	"os"
	"regexp"

	"gopkg.in/yaml.v3"
)

var envVarPattern = regexp.MustCompile(`\$\{([^}]+)}`)

// Load 从指定路径加载 YAML 配置，展开 ${VAR_NAME} 环境变量，并做启动时校验。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件: %w", err)
	}

	// 展开环境变量
	expanded := envVarPattern.ReplaceAllFunc(data, func(match []byte) []byte {
		varName := envVarPattern.FindSubmatch(match)[1]
		return []byte(os.Getenv(string(varName)))
	})

	var cfg Config
	if err := yaml.Unmarshal(expanded, &cfg); err != nil {
		return nil, fmt.Errorf("解析 YAML: %w", err)
	}

	if err := validate(&cfg); err != nil {
		return nil, fmt.Errorf("配置校验失败: %w", err)
	}

	return &cfg, nil
}

func validate(cfg *Config) error {
	if cfg.Server.Listen == "" {
		return fmt.Errorf("server.listen 不能为空")
	}
	if len(cfg.Auth.Keys) == 0 {
		return fmt.Errorf("auth.keys 不能为空")
	}
	for i, k := range cfg.Auth.Keys {
		if k.ID == "" {
			return fmt.Errorf("auth.keys[%d].id 不能为空", i)
		}
		if k.Value == "" {
			return fmt.Errorf("auth.keys[%d].value 不能为空", i)
		}
	}
	if len(cfg.Models) == 0 {
		return fmt.Errorf("models 不能为空")
	}

	// 先收集所有 deployment ID，用于引用完整性检查
	deploymentIDs := make(map[string]struct{}, len(cfg.Deployments))
	if len(cfg.Deployments) == 0 {
		return fmt.Errorf("deployments 不能为空")
	}
	for i, d := range cfg.Deployments {
		if d.ID == "" {
			return fmt.Errorf("deployments[%d].id 不能为空", i)
		}
		if d.BaseURL == "" {
			return fmt.Errorf("deployments[%d].base_url 不能为空", i)
		}
		if d.APIKey == "" {
			return fmt.Errorf("deployments[%d].api_key 不能为空", i)
		}
		if d.UpstreamModel == "" {
			return fmt.Errorf("deployments[%d].upstream_model 不能为空", i)
		}
		if d.Weight <= 0 {
			return fmt.Errorf("deployments[%d].weight 必须为正整数，当前值: %d", i, d.Weight)
		}
		deploymentIDs[d.ID] = struct{}{}
	}

	for i, m := range cfg.Models {
		if m.Alias == "" {
			return fmt.Errorf("models[%d].alias 不能为空", i)
		}
		if len(m.AllowedDeployments) == 0 {
			return fmt.Errorf("models[%d].allowed_deployments 不能为空", i)
		}
		for _, depID := range m.AllowedDeployments {
			if _, ok := deploymentIDs[depID]; !ok {
				return fmt.Errorf("models[%d].allowed_deployments 引用了不存在的 deployment %q", i, depID)
			}
		}
	}

	return nil
}
