# Remaining Findings Recheck

## 审查范围

- 用户本轮列出的 5 个 finding：
  - `internal/ingress/oai/chat_handler.go:173-178`
  - `internal/ingress/oai/chat_handler.go:97-115`
  - `internal/app/bootstrap.go:83-85`
  - `internal/observe/metrics.go:44-56`
  - `internal/observe/middleware.go:38-49`
- 相关实现与测试：
  - `cmd/gateway/main.go`
  - `internal/session/store.go`
  - `internal/app/bootstrap_test.go`
  - `internal/ingress/oai/chat_handler_test.go`
  - `internal/observe/middleware_test.go`
  - `internal/session/store_test.go`

## 结论

**这 5 个 finding 当前都不再成立。**

当前实现已经同时补上了：

- `fallback_to_body_hash` 的运行时回退逻辑
- `metrics_enabled=false` 时不暴露 `/metrics`
- `SessionsActive` 的新增绑定写入
- 过期 session 的 cleanup 与 gauge 同步
- panic 恢复返回 JSON OAI 风格错误

结合代码检查和测试结果，本轮没有发现这 5 个 finding 对应的剩余未修复问题。

## 核心发现

### Finding 1: `SessionsActive` 只增不减

- `internal/app/bootstrap.go` 新增 `SyncSessionMetrics(...)` 与 `StartCleanupLoop(...)`
- `cmd/gateway/main.go` 已在启动路径调用 `app.StartCleanupLoop(...)`
- `StartCleanupLoop(...)` 会周期性执行 `store.Cleanup()`，并用 `store.ActiveCount()` 刷新 `metrics.SessionsActive`
- 已补测试：
  - `TestStartCleanupLoopSyncsGaugePeriodically`
  - `TestSyncSessionMetricsDecrementsOnCleanup`

判断：**已修复**

### Finding 2: `fallback_to_body_hash` 未落地

- `internal/ingress/oai/chat_handler.go` 已在 header 缺失时回退到 `bodyHash(parsed.RawBody)`
- 已补测试：
  - `TestE2E_FallbackToBodyHashEnablesStickyWithoutHeader`
  - `TestE2E_FallbackToBodyHashDifferentBodyDifferentHash`
  - `TestE2E_FallbackToBodyHashDisabledNoSticky`

判断：**已修复**

### Finding 3: `metrics_enabled` 被忽略

- `internal/app/bootstrap.go` 仅在 `cfg.Observability.MetricsEnabled` 为 true 时挂载 metrics route
- 已补测试：`TestBuildHandler_MetricsDisabledReturns404`

判断：**已修复**

### Finding 4: `SessionsActive` 没有写入来源

- `internal/session/store.go` 的 `Bind(...)` 现在返回 `isNew`
- `internal/ingress/oai/chat_handler.go` 在首次绑定 session 时会 `metrics.SessionsActive.Inc()`
- 已补测试：`TestE2E_SessionBindUpdatesSessionsActive`

判断：**已修复**

### Finding 5: panic 恢复路径未复用 OAI 错误写法

- `internal/observe/middleware.go` 已不再使用 `http.Error(...)`
- 当前返回 `application/json` 且 body 为 OAI 风格错误结构
- 已补测试：`TestRecoverMiddlewareReturnsOAIErrorJSON`

判断：**已修复**

## 详细内容

### 本轮未发现新的有效问题

本轮检查里没有再发现会导致上述 5 个 finding 继续成立的实现缺口。  
其中第 5 项当前仍然是“手写同结构 JSON”，而不是直接复用 `httpx.WriteOAIError(...)`，但这已经不构成行为错误或契约不一致，只是实现层面的可选收敛，不作为本轮 review finding。

## 验证记录

- `go test ./internal/ingress/oai ./internal/app ./internal/observe ./internal/session`：通过
- `go test ./...`：通过
- `go vet ./...`：通过
- `go build ./...`：通过

## 未覆盖项

- 未验证超长运行周期下 cleanup loop 的资源开销，仅验证了功能正确性
- 未做真实并发压测来观察 session cleanup 与请求路径的竞争行为
