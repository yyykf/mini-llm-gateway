package catalog

import "fmt"

// Registry 是模型和 deployment 的运行时查找表。
type Registry struct {
	models      map[string]Model
	deployments map[string]Deployment
}

// NewRegistry 从配置编译好的 model 和 deployment 列表构建 registry。
func NewRegistry(models []Model, deployments []Deployment) *Registry {
	mm := make(map[string]Model, len(models))
	for _, m := range models {
		mm[m.Alias] = m
	}
	dm := make(map[string]Deployment, len(deployments))
	for _, d := range deployments {
		dm[d.ID] = d
	}
	return &Registry{models: mm, deployments: dm}
}

// GetModel 按 alias 获取模型定义。
func (r *Registry) GetModel(alias string) (*Model, error) {
	m, ok := r.models[alias]
	if !ok {
		return nil, fmt.Errorf("模型 %q 不存在", alias)
	}
	return &m, nil
}

// GetDeployments 按 ID 列表获取 deployment。任一 ID 不存在则返回错误。
func (r *Registry) GetDeployments(ids []string) ([]Deployment, error) {
	result := make([]Deployment, 0, len(ids))
	for _, id := range ids {
		d, ok := r.deployments[id]
		if !ok {
			return nil, fmt.Errorf("deployment %q 不存在", id)
		}
		result = append(result, d)
	}
	return result, nil
}
