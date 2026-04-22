# 修复审查报告高优先级问题

## 任务目标

基于 2026-04-21 架构审查报告，按 TDD 流程修复 4 个高优先级问题。

## 执行步骤

### Fix #3: Retry-After 接入 MarkCoolingWithRetryAfter
- **问题**：`ReportFailure` 只用 config cooldown，忽略上游 Retry-After
- **改动**：
  - `selector.go`: `ReportFailure` 增加 `retryAfter time.Duration` 参数，内部调用 `MarkCoolingWithRetryAfter`
  - `chat_handler.go`: 传入 `retryAfterDur` 而非丢弃
- **测试**：`TestReportFailureUsesRetryAfter`, `TestReportFailureConfigLargerThanRetryAfter`

### Fix #4: 网络错误触发 deployment 冷却
- **问题**：`execErr != nil` 分支只做 excludeIDs，不触发跨请求冷却
- **改动**：`chat_handler.go` 在 execErr 分支增加 `ReportFailure` 调用
- **测试**：`TestE2E_TransportErrorTriggersCooldown`

### Fix #2: SSE 流式透传（边读边写）
- **问题**：`handleStream` 先 `io.ReadAll` 整包读完再写回，破坏 SSE 语义
- **改动**：
  - `adapter.go`: 重写 `handleStream`，StreamReader 闭包从 resp.Body 逐行读取，每个 SSE 事件后 Flush，同时窥探 usage
  - `chat_handler.go`: `writeResult` 调整为先 stream 再记录 token 指标（usage 在 streaming 后才可用）
  - 删除无用的 `peekStreamUsage` 函数
- **测试**：`TestAdapterStreamFlushesIncrementally`

### Fix #1: main.go 真实 bootstrap 装配
- **问题**：入口 main.go 是 healthz-only stub，不提供核心能力
- **改动**：
  - `bootstrap.go`: 新增 `Build(*config.Config) (http.Handler, error)`，完成 config→domain 类型转换、全链路组件装配、路由注册
  - `main.go`: 从 `config.Load` 加载配置 → `app.Build` 构建 handler → 启动 HTTP 服务
- **测试**：`TestBuildHandler_ChatCompletions`, `TestBuildHandler_Healthz`, `TestBuildHandler_Metrics`, `TestBuildHandler_UnauthorizedReturns401`

## 关键决策

1. SSE streaming 中 usage 通过闭包捕获 `result` 指针，在 StreamReader 执行期间写入，无需改 `StreamReader` 签名
2. `writeResult` 中指标记录移到 stream 完成之后，确保流式响应的 usage 能被正确采集
3. `Build` 函数使用独立的 `prometheus.Registry`，避免污染全局 default registry

## 结果总结

- `go test ./...` 全绿
- `go vet ./...` 通过
- `go build ./...` 通过
- 新增测试 7 个，覆盖 retry-after 冷却、网络错误冷却、SSE 增量 flush、完整 bootstrap 链路
