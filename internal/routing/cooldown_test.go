package routing

import (
	"testing"
	"time"
)

func TestCooldownTrackerMarkAndCheck(t *testing.T) {
	ct := NewCooldownTracker()

	ct.MarkCooling("dep-east", 100*time.Millisecond)

	if !ct.IsCooling("dep-east") {
		t.Error("expected dep-east to be cooling")
	}
	if ct.IsCooling("dep-west") {
		t.Error("expected dep-west to not be cooling")
	}
}

func TestCooldownTrackerExpires(t *testing.T) {
	ct := NewCooldownTracker()
	ct.MarkCooling("dep-east", 5*time.Millisecond)

	time.Sleep(10 * time.Millisecond)

	if ct.IsCooling("dep-east") {
		t.Error("expected cooldown to have expired")
	}
}

func TestCooldownTrackerUsesMaxDuration(t *testing.T) {
	ct := NewCooldownTracker()

	// 配置 cooldown 10ms，Retry-After 50ms -> 应取 50ms
	ct.MarkCoolingWithRetryAfter("dep-east", 10*time.Millisecond, 50*time.Millisecond)

	time.Sleep(15 * time.Millisecond)
	// 10ms 已过，但 50ms 未过 -> 仍在冷却
	if !ct.IsCooling("dep-east") {
		t.Error("expected dep-east still cooling (retry-after not expired)")
	}

	time.Sleep(40 * time.Millisecond)
	// 55ms 已过 -> 冷却结束
	if ct.IsCooling("dep-east") {
		t.Error("expected cooldown expired after retry-after")
	}
}
