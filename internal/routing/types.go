package routing

import "github.com/yyykf/mini-llm-gateway/internal/catalog"

// SelectRequest 路由选择请求。
type SelectRequest struct {
	ModelAlias string
	SessionID  string
	ExcludeIDs []string // 重试时排除已失败的 deployment
}

// SelectedTarget 路由选择结果。
type SelectedTarget struct {
	Deployment catalog.Deployment
}
