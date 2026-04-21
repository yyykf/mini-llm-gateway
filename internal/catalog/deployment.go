package catalog

import "time"

type Deployment struct {
	ID            string
	Provider      ProviderKind
	BaseURL       string
	UpstreamModel string
	APIKey        string
	Weight        int
	Capabilities  []string
	Cooldown      time.Duration
	MaxFails      int
	Timeout       time.Duration
}
