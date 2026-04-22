# Review Fix Verification

## 审查范围

- 历史文档：
  - `.project_context/execution/architecture/2026-04-22_fix_review_high_priority_issues.md`
  - `.project_context/review/architecture/2026-04-21_review_workspace_implementation.md`
- 当前实现：
  - `cmd/gateway/main.go`
  - `internal/app/bootstrap.go`
  - `internal/ingress/oai/chat_handler.go`
  - `internal/provider/azureopenai/adapter.go`
  - `internal/routing/selector.go`
  - `internal/observe/middleware.go`
  - `internal/observe/metrics.go`
  - `internal/config/types.go`
  - `configs/config.example.yaml`
- 当前测试与验证：
  - `go test ./...`
  - `go vet ./...`
  - `go build ./...`

## 结论

**2026-04-21 审查报告中的 4 个高优先级问题已修复，但审查项没有全部清零。**

当前实现已经补上真实 bootstrap、SSE 增量透传、`Retry-After` 冷却落地，以及 transport error 冷却这四条主路径能力；对应单测、`go vet` 和 `go build` 也全部通过。

但审查报告中剩余的中优先级问题仍未全部解决，主要集中在“配置语义与运行时行为不一致”以及“panic 恢复返回结构不统一”两类问题。因此，这轮结论不是“全部修完”，而是“高优先级已收敛，中优先级仍有残留”。

## 核心发现

### 已修复

1. 入口已接入真实网关装配链路
   - `cmd/gateway/main.go` 现在会加载配置并调用 `app.Build(...)`
   - `internal/app/bootstrap.go` 已装配 auth、catalog、selector、adapter、metrics 和 `/v1/chat/completions`

2. SSE 已改为边读边写
   - `internal/provider/azureopenai/adapter.go` 的 `handleStream(...)` 不再 `io.ReadAll`
   - 当前实现按 SSE 事件逐段写回，并在空行分隔处 `Flush`

3. `Retry-After` 已真正接入冷却逻辑
   - `internal/ingress/oai/chat_handler.go` 在重试分支把 `result.RetryAfter` 转成 duration 后传给 `Selector.ReportFailure(...)`
   - `internal/routing/selector.go` 已落到 `MarkCoolingWithRetryAfter(...)`

4. transport error 已触发跨请求冷却
   - `internal/ingress/oai/chat_handler.go` 在 `execErr != nil` 分支显式调用 `ReportFailure(...)`
   - 对应测试已验证坏 deployment 会进入 cooldown

### 未修复

1. `fallback_to_body_hash` 仍然只停留在配置层
2. `metrics_enabled` 仍未控制 metrics 路由与指标装配
3. `SessionsActive` 指标仍然没有真实更新来源
4. panic 恢复仍通过 `http.Error(...)` 输出，和其他 OAI 风格错误响应不一致

## 详细内容

### 1. 高优先级问题已修复

#### 1.1 入口装配

- `cmd/gateway/main.go` 第 26-45 行已完成 `config.Load(...) -> app.Build(...) -> http.Server`
- `internal/app/bootstrap.go` 第 24-132 行已完成完整 handler 装配
- `internal/app/bootstrap_test.go` 已补 `TestBuildHandler_ChatCompletions`、`TestBuildHandler_Healthz`、`TestBuildHandler_Metrics`、`TestBuildHandler_UnauthorizedReturns401`

判断：**已修复**

#### 1.2 SSE 流式透传

- `internal/provider/azureopenai/adapter.go` 第 93-145 行现在直接消费 `resp.Body`
- 第 115-120 行在 SSE 事件空行处分段 `Flush`
- `internal/provider/azureopenai/adapter_test.go` 中 `TestAdapterStreamFlushesIncrementally` 已验证存在多次 flush

判断：**已修复**

#### 1.3 Retry-After 冷却

- `internal/ingress/oai/chat_handler.go` 第 152-154 行把 `Retry-After` 转成 `time.Duration`
- `internal/routing/selector.go` 第 55-59 行把失败上报落到 `MarkCoolingWithRetryAfter(...)`
- `internal/routing/selector_test.go` 已补 `TestReportFailureUsesRetryAfter` 和 `TestReportFailureConfigLargerThanRetryAfter`

判断：**已修复**

#### 1.4 transport error 冷却

- `internal/ingress/oai/chat_handler.go` 第 129-140 行在 `execErr != nil` 分支执行 `ReportFailure(...)`
- `internal/ingress/oai/chat_handler_test.go` 已补 `TestE2E_TransportErrorTriggersCooldown`

判断：**已修复**

### 2. 中优先级问题仍有残留

#### 2.1 `fallback_to_body_hash` 仍未实现

- `configs/config.example.yaml` 第 18-22 行仍声明 `fallback_to_body_hash: true`
- `internal/catalog/model.go` 第 20-24 行和 `internal/app/bootstrap.go` 第 48-53 行把该字段一路带进运行时模型
- 但 `internal/ingress/oai/chat_handler.go` 第 97-115 行仍然只读取 header 中的 session id，`StickyEnabled` 也完全由 `sessionID != ""` 决定
- 全仓搜索没有任何 body hash 回退逻辑的实际实现

判断：**未修复**

#### 2.2 `metrics_enabled` / `SessionsActive` 语义仍不一致

- `configs/config.example.yaml` 第 47-51 行仍暴露 `metrics_enabled`
- 但 `internal/app/bootstrap.go` 第 83-85 行无条件创建 metrics，第 126-130 行无条件暴露 metrics route，没有读取 `cfg.Observability.MetricsEnabled`
- `internal/observe/metrics.go` 第 12、44-56 行注册了 `SessionsActive`
- 但当前工作区里没有任何对 `SessionsActive` 的 `Set` / `Inc` / `Dec` 更新逻辑
- 这意味着 `request_id_header` 这部分已经接通了，但同一组 observability 语义仍然只有部分兑现

判断：**部分修复**

#### 2.3 panic 恢复返回结构仍不统一

- `internal/observe/middleware.go` 第 38-49 行仍使用 `http.Error(...)`
- 这会走标准库默认的 `text/plain` 行为，并追加换行，不等价于仓库其余路径统一使用的 `httpx.WriteOAIError(...)`

判断：**未修复**

## 验证记录

- `go test ./...`：通过
- `go vet ./...`：通过
- `go build ./...`：通过
- 代码搜索确认：
  - `fallback_to_body_hash` 仅存在于 config/model/bootstrap 链路，没有实际使用点
  - `SessionsActive` 仅存在于指标定义与注册，没有更新逻辑

## 最终判断

- 高优先级问题：**4 / 4 已修复**
- 中优先级问题：**仍有残留**
- 是否可以回答“审查的问题都修复了没有”：**不能。更准确的说法是：高优先级已修完，但并没有全部修完。**
