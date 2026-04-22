# Review Fix Verification Recheck

## 审查范围

- 用户明确要求复核的 4 个 finding：
  - `internal/ingress/oai/chat_handler.go`
  - `internal/app/bootstrap.go`
  - `internal/observe/metrics.go`
  - `internal/observe/middleware.go`
- 相关实现与测试：
  - `internal/session/store.go`
  - `internal/ingress/oai/chat_handler_test.go`
  - `internal/app/bootstrap_test.go`
  - `internal/observe/middleware_test.go`
  - `internal/session/store_test.go`

## 结论

**原来的 4 个 finding 里，1 / 2 / 4 已修复；3 这个 finding 的原始表述已不再成立，但还留有一个更小的后续问题。**

当前代码已经补上：

- `fallback_to_body_hash` 的实际回退逻辑
- `metrics_enabled=false` 时不再暴露 `/metrics`
- panic 恢复返回 JSON OAI 风格错误
- `SessionsActive` 不再永久停留在默认值

但是 `SessionsActive` 现在仍然是“只增不减”的 gauge：首次绑定会 `Inc()`，但 session 过期或 cleanup 时没有任何对应回写，长时间运行后可能高估真实活跃数。因此，如果标准是“原始 finding 是否逐字仍成立”，答案接近“已修”；如果标准是“指标语义是否已经完全闭环”，答案是“还没有”。

## 核心发现

### Finding 1: `fallback_to_body_hash`

- `internal/ingress/oai/chat_handler.go` 已在无 sticky header 时回退到 `bodyHash(parsed.RawBody)`
- 已补测试：
  - `TestE2E_FallbackToBodyHashEnablesStickyWithoutHeader`
  - `TestE2E_FallbackToBodyHashDifferentBodyDifferentHash`
  - `TestE2E_FallbackToBodyHashDisabledNoSticky`

判断：**已修复**

### Finding 2: `metrics_enabled`

- `internal/app/bootstrap.go` 已改为仅在 `cfg.Observability.MetricsEnabled` 为 true 时挂载 metrics route
- 已补测试：`TestBuildHandler_MetricsDisabledReturns404`

判断：**已修复**

备注：
- 当前实现仍会无条件创建 metrics registry 和 `observe.Metrics`，只是当 `metrics_enabled=false` 时不再暴露 `/metrics`
- 这更像“关闭暴露而非关闭采集”，但原 finding 里“配置被忽略、运行时行为不变”的问题已不再成立

### Finding 3: `SessionsActive`

- `internal/session/store.go` 的 `Bind(...)` 现在返回 `isNew`
- `internal/ingress/oai/chat_handler.go` 在首次绑定 session 时会 `h.Metrics.SessionsActive.Inc()`
- 已补测试：`TestE2E_SessionBindUpdatesSessionsActive`

判断：**原 finding 已修复，但仍有后续准确性风险**

残留风险：

- 当前只有“新增绑定”会 `Inc()`
- session 过期、`Cleanup()` 或未来主动删除时，没有任何 `Dec()` / `Set()` 回写
- `ActiveCount()` 也是直接返回 map 长度，不会过滤尚未 cleanup 的过期条目
- 这意味着 gauge 不会再长期卡在 0，但长时间运行后仍可能偏高

### Finding 4: panic 恢复返回 OAI 错误

- `internal/observe/middleware.go` 已不再使用 `http.Error(...)`
- 当前会显式返回 `application/json` 和 OAI 风格错误 JSON
- 已补测试：`TestRecoverMiddlewareReturnsOAIErrorJSON`

判断：**已修复**

备注：
- 当前仍是手写 JSON，而不是直接复用 `httpx.WriteOAIError(...)`
- 这是实现复用层面的轻微重复，不再是对外契约错误

## 详细内容

### 仍然保留的一个问题

1. `SessionsActive` 现在有写入来源，但没有回收路径。
   - 这不是上次 finding 的原话，但它会继续影响指标准确性。
   - 如果后续要把该指标作为真实运营/运维信号，需要补至少一种收敛方式：
     - session cleanup 时同步 `Dec()`
     - 或在安全位置基于 `store.ActiveCount()` 定期 `Set()`
     - 或把 `ActiveCount()` 改成只统计未过期条目，再配合刷新

## 验证记录

- `go test ./internal/ingress/oai ./internal/app ./internal/observe ./internal/session`：通过
- `go test ./...`：通过
- `go vet ./...`：通过
- `go build ./...`：通过

## 最终判断

- Finding 1：**已修复**
- Finding 2：**已修复**
- Finding 3：**原问题已修，但仍有后续准确性问题**
- Finding 4：**已修复**
