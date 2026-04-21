package session

import (
	"sync"
	"time"
)

type entry struct {
	deploymentID string
	expiresAt    time.Time
}

// Store 是基于内存的 session 粘性绑定存储。
type Store struct {
	mu      sync.RWMutex
	entries map[string]entry // key: sessionID + "|" + modelAlias
}

// NewStore 创建一个空的 session store。
func NewStore() *Store {
	return &Store{entries: make(map[string]entry)}
}

func storeKey(sessionID, modelAlias string) string {
	return sessionID + "|" + modelAlias
}

// Bind 绑定 session 到指定 deployment。
func (s *Store) Bind(sessionID, modelAlias, deploymentID string, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[storeKey(sessionID, modelAlias)] = entry{
		deploymentID: deploymentID,
		expiresAt:    time.Now().Add(ttl),
	}
}

// Lookup 查找 session 绑定的 deployment。过期则返回 miss。
func (s *Store) Lookup(sessionID, modelAlias string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[storeKey(sessionID, modelAlias)]
	if !ok || time.Now().After(e.expiresAt) {
		return "", false
	}
	return e.deploymentID, true
}

// Cleanup 删除已过期的条目，返回清除数量。
func (s *Store) Cleanup() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	removed := 0
	for k, e := range s.entries {
		if now.After(e.expiresAt) {
			delete(s.entries, k)
			removed++
		}
	}
	return removed
}
