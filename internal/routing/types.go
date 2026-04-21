package routing

import (
	"time"

	"github.com/code4j-org/llm-gateway/internal/catalog"
)

// SelectRequest 路由选择请求。
type SelectRequest struct {
	ModelAlias    string
	Family        catalog.EndpointFamily
	SessionID     string
	StickyEnabled bool
	SessionTTL    time.Duration
	ExcludeIDs    []string // 重试时排除已失败的 deployment
}

// SelectedTarget 路由选择结果。
type SelectedTarget struct {
	Deployment catalog.Deployment
	Attempt    int
}
