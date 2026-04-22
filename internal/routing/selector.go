package routing

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/code4j-org/llm-gateway/internal/catalog"
	"github.com/code4j-org/llm-gateway/internal/session"
)

// Selector 负责从候选 deployment 中选出目标。
type Selector struct {
	sessions *session.Store
	cooldown *CooldownTracker
}

// NewSelector 创建选择器。
func NewSelector(sessions *session.Store, cooldown *CooldownTracker) *Selector {
	return &Selector{sessions: sessions, cooldown: cooldown}
}

// Select 从候选 deployment 中选择一个目标。
func (s *Selector) Select(_ context.Context, req SelectRequest, candidates []catalog.Deployment) (*SelectedTarget, error) {
	// 1. 尝试 sticky session
	if req.StickyEnabled && req.SessionID != "" {
		if depID, ok := s.sessions.Lookup(req.SessionID, req.ModelAlias); ok {
			for _, d := range candidates {
				if d.ID == depID && !s.cooldown.IsCooling(d.ID) && !isExcluded(d.ID, req.ExcludeIDs) {
					return &SelectedTarget{Deployment: d}, nil
				}
			}
			// sticky 目标不可用，fallthrough 到加权选择
		}
	}

	// 2. 过滤掉冷却中和被排除的 deployment
	available := make([]catalog.Deployment, 0, len(candidates))
	for _, d := range candidates {
		if !s.cooldown.IsCooling(d.ID) && !isExcluded(d.ID, req.ExcludeIDs) {
			available = append(available, d)
		}
	}

	if len(available) == 0 {
		return nil, fmt.Errorf("no_available_deployment: 模型 %q 无可用 deployment", req.ModelAlias)
	}

	// 3. 加权随机选择
	selected := weightedRandom(available)
	return &SelectedTarget{Deployment: selected}, nil
}

// ReportFailure 上报失败，触发冷却。retryAfter 来自上游 Retry-After header，
// 实际冷却取 max(config cooldown, retryAfter)。
func (s *Selector) ReportFailure(_ context.Context, target SelectedTarget, statusCode int, retryAfter time.Duration) {
	s.cooldown.MarkCoolingWithRetryAfter(target.Deployment.ID, target.Deployment.Cooldown, retryAfter)
}

func isExcluded(id string, excludes []string) bool {
	for _, ex := range excludes {
		if ex == id {
			return true
		}
	}
	return false
}

func weightedRandom(deps []catalog.Deployment) catalog.Deployment {
	totalWeight := 0
	for _, d := range deps {
		totalWeight += d.Weight
	}
	r := rand.IntN(totalWeight)
	for _, d := range deps {
		r -= d.Weight
		if r < 0 {
			return d
		}
	}
	return deps[len(deps)-1]
}
