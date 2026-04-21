package config

import "time"

type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Auth          AuthConfig          `yaml:"auth"`
	Models        []ModelConfig       `yaml:"models"`
	Deployments   []DeploymentConfig  `yaml:"deployments"`
	Observability ObservabilityConfig `yaml:"observability"`
	Body          BodyConfig          `yaml:"body"`
	Retry         RetryConfig         `yaml:"retry"`
}

type ServerConfig struct {
	Listen          string        `yaml:"listen"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	WriteTimeout    time.Duration `yaml:"write_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

type AuthConfig struct {
	Keys []KeyConfig `yaml:"keys"`
}

type KeyConfig struct {
	ID          string   `yaml:"id"`
	Value       string   `yaml:"value"`
	AllowModels []string `yaml:"allow_models"`
}

type ModelConfig struct {
	Alias              string        `yaml:"alias"`
	EndpointFamilies   []string      `yaml:"endpoint_families"`
	AllowedDeployments []string      `yaml:"allowed_deployments"`
	Routing            RoutingConfig `yaml:"routing"`
}

type RoutingConfig struct {
	Strategy           string        `yaml:"strategy"`
	StickyHeader       string        `yaml:"sticky_header"`
	FallbackToBodyHash bool          `yaml:"fallback_to_body_hash"`
	SessionTTL         time.Duration `yaml:"session_ttl"`
}

type DeploymentConfig struct {
	ID            string        `yaml:"id"`
	Provider      string        `yaml:"provider"`
	BaseURL       string        `yaml:"base_url"`
	UpstreamModel string        `yaml:"upstream_model"`
	APIKey        string        `yaml:"api_key"`
	Weight        int           `yaml:"weight"`
	Capabilities  []string      `yaml:"capabilities"`
	Cooldown      time.Duration `yaml:"cooldown"`
	MaxFails      int           `yaml:"max_fails"`
	Timeout       time.Duration `yaml:"timeout"`
}

type ObservabilityConfig struct {
	LogLevel        string `yaml:"log_level"`
	MetricsEnabled  bool   `yaml:"metrics_enabled"`
	MetricsPath     string `yaml:"metrics_path"`
	RequestIDHeader string `yaml:"request_id_header"`
}

type BodyConfig struct {
	MaxSize string `yaml:"max_size"`
}

type RetryConfig struct {
	MaxAttempts   int   `yaml:"max_attempts"`
	RetryStatuses []int `yaml:"retry_statuses"`
}
