# 审查问题修复复核

## 任务目标

对用户再次指出的 4 个 review finding 做定点复核，确认当前代码是否已经修复，并说明是否还存在新的残留风险。

## 执行步骤

1. 对照 4 个 finding 重新检查当前实现：
   - `chat_handler.go`
   - `bootstrap.go`
   - `metrics.go`
   - `middleware.go`
   - `session/store.go`
2. 检查是否补上对应测试。
3. 运行：
   - `go test ./internal/ingress/oai ./internal/app ./internal/observe ./internal/session`
   - `go test ./...`
   - `go vet ./...`
   - `go build ./...`
4. 输出新的审查报告，区分“原 finding 是否还成立”和“是否存在新的更小问题”。

## 关键决策

1. 原 finding 是否修复，按当前代码和测试判断，不沿用上一轮结论。
2. 对 `SessionsActive` 这类指标问题，区分“已开始写入”与“生命周期精确闭环”两个层次。
3. 对 `metrics_enabled`，优先按外部可观察行为判断该配置是否仍被忽略。

## 结果总结

- `fallback_to_body_hash`：已修复
- `metrics_enabled`：已修复
- panic 恢复 JSON OAI 错误：已修复
- `SessionsActive`：
  - 原 finding“没有写入来源”已修复
  - 但 gauge 仍然只增不减，后续仍可能高估真实活跃数
- 校验结果：
  - `go test ./...` 通过
  - `go vet ./...` 通过
  - `go build ./...` 通过
