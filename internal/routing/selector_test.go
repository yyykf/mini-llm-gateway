package routing

import (
	"context"
	"testing"
	"time"

	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/session"
)

func twoDeployments() []catalog.Deployment {
	return []catalog.Deployment{
		{
			ID:       "dep-east",
			Weight:   3,
			Cooldown: 60 * time.Second,
		},
		{
			ID:       "dep-west",
			Weight:   2,
			Cooldown: 60 * time.Second,
		},
	}
}

func TestSelectorWeightedDistribution(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	deps := twoDeployments()
	counts := map[string]int{}
	total := 1000

	for i := 0; i < total; i++ {
		target, err := sel.Select(context.Background(), SelectRequest{
			ModelAlias: "gpt-4o",
			Family:     catalog.EndpointChatCompletions,
		}, deps)
		if err != nil {
			t.Fatalf("Select: %v", err)
		}
		counts[target.Deployment.ID]++
	}

	// weight 3:2 -> dep-east 应该占约 60%（允许 50%-70% 范围）
	eastRatio := float64(counts["dep-east"]) / float64(total)
	if eastRatio < 0.50 || eastRatio > 0.70 {
		t.Errorf("expected dep-east ratio ~0.60, got %.2f (east=%d west=%d)", eastRatio, counts["dep-east"], counts["dep-west"])
	}
}

func TestSelectorStickySession(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	deps := twoDeployments()

	// 第一次选择，带 session
	first, err := sel.Select(context.Background(), SelectRequest{
		ModelAlias:    "gpt-4o",
		Family:        catalog.EndpointChatCompletions,
		SessionID:     "sess-abc",
		StickyEnabled: true,
		SessionTTL:    30 * time.Minute,
	}, deps)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}

	// 绑定 session（实际场景中由 handler 在成功后调用）
	store.Bind("sess-abc", "gpt-4o", first.Deployment.ID, 30*time.Minute)

	// 后续请求应该命中同一个 deployment
	for i := 0; i < 10; i++ {
		target, err := sel.Select(context.Background(), SelectRequest{
			ModelAlias:    "gpt-4o",
			Family:        catalog.EndpointChatCompletions,
			SessionID:     "sess-abc",
			StickyEnabled: true,
			SessionTTL:    30 * time.Minute,
		}, deps)
		if err != nil {
			t.Fatalf("Select: %v", err)
		}
		if target.Deployment.ID != first.Deployment.ID {
			t.Errorf("sticky broken: got %q, want %q", target.Deployment.ID, first.Deployment.ID)
		}
	}
}

func TestSelectorSkipsCoolingDeployment(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	deps := twoDeployments()

	// 将 dep-east 标记为冷却
	ct.MarkCooling("dep-east", 1*time.Hour)

	target, err := sel.Select(context.Background(), SelectRequest{
		ModelAlias: "gpt-4o",
		Family:     catalog.EndpointChatCompletions,
	}, deps)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if target.Deployment.ID != "dep-west" {
		t.Errorf("expected dep-west (dep-east is cooling), got %q", target.Deployment.ID)
	}
}

func TestSelectorAllCoolingReturnsError(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	deps := twoDeployments()

	ct.MarkCooling("dep-east", 1*time.Hour)
	ct.MarkCooling("dep-west", 1*time.Hour)

	_, err := sel.Select(context.Background(), SelectRequest{
		ModelAlias: "gpt-4o",
		Family:     catalog.EndpointChatCompletions,
	}, deps)
	if err == nil {
		t.Error("expected error when all deployments cooling, got nil")
	}
}

func TestReportFailureUsesRetryAfter(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	dep := catalog.Deployment{
		ID:       "dep-east",
		Weight:   1,
		Cooldown: 10 * time.Millisecond,
	}
	target := SelectedTarget{Deployment: dep}

	// retryAfter(50ms) > config cooldown(10ms) -> 应取 50ms
	sel.ReportFailure(context.Background(), target, 429, 50*time.Millisecond)

	// 15ms 后: config cooldown 已过，但 retryAfter 未过 -> 仍在冷却
	time.Sleep(15 * time.Millisecond)
	if !ct.IsCooling("dep-east") {
		t.Error("expected dep-east still cooling (retry-after 50ms not expired, only 15ms passed)")
	}

	// 再等 40ms (总 55ms) -> retryAfter 也过了 -> 冷却结束
	time.Sleep(40 * time.Millisecond)
	if ct.IsCooling("dep-east") {
		t.Error("expected cooldown expired after retry-after duration")
	}
}

func TestReportFailureConfigLargerThanRetryAfter(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	dep := catalog.Deployment{
		ID:       "dep-east",
		Weight:   1,
		Cooldown: 50 * time.Millisecond,
	}
	target := SelectedTarget{Deployment: dep}

	// retryAfter(10ms) < config cooldown(50ms) -> 应取 50ms
	sel.ReportFailure(context.Background(), target, 429, 10*time.Millisecond)

	time.Sleep(15 * time.Millisecond)
	// 10ms retryAfter 已过，但 config 50ms 未过 -> 仍在冷却
	if !ct.IsCooling("dep-east") {
		t.Error("expected dep-east still cooling (config cooldown 50ms not expired)")
	}
}

func TestSelectorExcludesDeployment(t *testing.T) {
	store := session.NewStore()
	ct := NewCooldownTracker()
	sel := NewSelector(store, ct)

	deps := twoDeployments()

	// 排除 dep-east（重试场景）
	target, err := sel.Select(context.Background(), SelectRequest{
		ModelAlias: "gpt-4o",
		Family:     catalog.EndpointChatCompletions,
		ExcludeIDs: []string{"dep-east"},
	}, deps)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if target.Deployment.ID != "dep-west" {
		t.Errorf("expected dep-west, got %q", target.Deployment.ID)
	}
}
