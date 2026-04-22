# 审查问题修复核查

## 任务目标

核查 2026-04-21 审查报告中的问题在当前工作区是否已经修复，并给出基于当前代码和测试结果的结论。

## 执行步骤

1. 读取历史审查报告和 2026-04-22 的修复执行记录，整理待验证问题清单。
2. 回到当前工作区核对关键实现：
   - `cmd/gateway/main.go`
   - `internal/app/bootstrap.go`
   - `internal/ingress/oai/chat_handler.go`
   - `internal/provider/azureopenai/adapter.go`
   - `internal/routing/selector.go`
   - `internal/observe/middleware.go`
   - `internal/observe/metrics.go`
3. 检查新增测试是否覆盖主路径修复项。
4. 运行 `go test ./...`、`go vet ./...`、`go build ./...` 作为本轮验证。
5. 输出新的审查报告，明确“已修复”和“未修复”边界。

## 关键决策

1. 以当前仓库真实代码和测试结果为准，不直接沿用旧审查结论。
2. 对“配置项是否生效”这类问题，既看字段是否存在，也看运行时是否真的读取并作用到 handler / route / metric。
3. 对历史高优先级问题，必须同时看到实现改动和测试覆盖，才认定为已修复。

## 结果总结

- 4 个高优先级问题已修复：
  - 真实 bootstrap 已接通
  - SSE 改为边读边写
  - `Retry-After` 已参与冷却时长计算
  - transport error 已触发 deployment 冷却
- 审查问题没有全部修完，仍残留中优先级问题：
  - `fallback_to_body_hash` 未实现
  - `metrics_enabled` 未生效
  - `SessionsActive` 无更新来源
  - panic 恢复错误格式仍不统一
- 本轮验证结果：
  - `go test ./...` 通过
  - `go vet ./...` 通过
  - `go build ./...` 通过
