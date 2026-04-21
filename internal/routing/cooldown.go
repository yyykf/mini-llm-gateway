package routing

import (
	"sync"
	"time"
)

// CooldownTracker 跟踪 deployment 的冷却状态。
type CooldownTracker struct {
	mu    sync.RWMutex
	until map[string]time.Time // deploymentID -> coolUntil
}

// NewCooldownTracker 创建 tracker。
func NewCooldownTracker() *CooldownTracker {
	return &CooldownTracker{until: make(map[string]time.Time)}
}

// MarkCooling 将 deployment 标记为冷却，持续 duration。
func (ct *CooldownTracker) MarkCooling(deploymentID string, duration time.Duration) {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	ct.until[deploymentID] = time.Now().Add(duration)
}

// MarkCoolingWithRetryAfter 取 max(configCooldown, retryAfter) 作为冷却时长。
func (ct *CooldownTracker) MarkCoolingWithRetryAfter(deploymentID string, configCooldown, retryAfter time.Duration) {
	d := configCooldown
	if retryAfter > d {
		d = retryAfter
	}
	ct.MarkCooling(deploymentID, d)
}

// IsCooling 检查 deployment 当前是否处于冷却中。
func (ct *CooldownTracker) IsCooling(deploymentID string) bool {
	ct.mu.RLock()
	defer ct.mu.RUnlock()
	until, ok := ct.until[deploymentID]
	if !ok {
		return false
	}
	return time.Now().Before(until)
}
