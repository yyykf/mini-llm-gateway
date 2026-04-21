package observe

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestMetricsRegistration(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)

	if m.RequestsTotal == nil {
		t.Error("RequestsTotal is nil")
	}
	if m.RequestDuration == nil {
		t.Error("RequestDuration is nil")
	}
	if m.RetryTotal == nil {
		t.Error("RetryTotal is nil")
	}
	if m.TokensPrompt == nil {
		t.Error("TokensPrompt is nil")
	}
	if m.TokensCompletion == nil {
		t.Error("TokensCompletion is nil")
	}

	// 验证注册成功
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(families) == 0 {
		t.Error("expected at least one metric family registered")
	}
}
