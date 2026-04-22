# Workspace Implementation Review

## 审查范围

- 入口与启动：`cmd/gateway/main.go`、`internal/app/bootstrap.go`
- 核心链路：`internal/ingress/oai`、`internal/provider/azureopenai`、`internal/routing`、`internal/session`
- 支撑模块：`internal/auth`、`internal/config`、`internal/observe`、`internal/shared/httpx`
- 示例配置：`configs/config.example.yaml`
- 测试覆盖：`internal/**/*_test.go`

## 结论

**当前实现不建议直接合并或部署，需要先修复 4 个高优先级问题。**

现有单元测试和 `go vet` 均通过，但测试集没有覆盖几条最关键的运行时契约，因此掩盖了主路径缺陷。最严重的问题集中在：

- 可执行入口尚未装配真实网关能力
- SSE 所谓“流式透传”实际被整体缓存
- `429 Retry-After` 已解析但未真正生效
- 网络类上游失败不会触发跨请求冷却

## 核心发现

### 1. 启动入口仍是 healthz-only stub

- 位置：`cmd/gateway/main.go`
- 问题：`-config` 参数未使用，进程只挂了 `/healthz`，没有装配 auth、registry、selector、chat handler、metrics。
- 影响：二进制可以启动，但无法提供仓库宣称的 Phase 1 核心能力；这是交付级阻塞问题。

### 2. 流式响应被整体读完后再写回，破坏 SSE 语义

- 位置：`internal/provider/azureopenai/adapter.go`
- 问题：`handleStream` 中先 `io.ReadAll(resp.Body)`，再通过 `StreamReader` 一次性写回。
- 影响：客户端拿不到逐 chunk 增量输出，长响应的首 token 延迟会被拉到整次上游完成后；同时把流式响应退化成整包缓存，增加内存压力。

### 3. `Retry-After` 只解析不落地

- 位置：`internal/ingress/oai/chat_handler.go`、`internal/routing/selector.go`
- 问题：`result.RetryAfter` 已被解析，但冷却时长仍只用 deployment 配置值，`MarkCoolingWithRetryAfter` 完全没有被接上。
- 影响：遇到限流时，网关会比上游要求更早重新打回被限流 deployment，导致抖动和不必要失败。

### 4. 传输错误不会触发 deployment 冷却

- 位置：`internal/ingress/oai/chat_handler.go`
- 问题：当 `Adapter.Execute` 返回网络错误、超时、连接失败时，只在当前请求里 `exclude`，没有对 deployment 做冷却。
- 影响：坏节点会在后续请求中持续被选中，导致跨请求反复命中同一故障节点。

### 5. 部分配置与指标字段目前是“声明了但没生效”

- 位置：`configs/config.example.yaml`、`internal/config/types.go`、`internal/ingress/oai/chat_handler.go`、`internal/observe/metrics.go`
- 具体项：
  - `fallback_to_body_hash` 已定义，但 handler 只读取 `X-Session-ID`
  - `metrics_enabled` / `request_id_header` 还没有实际启动装配路径
  - `SessionsActive` 已注册，但没有任何更新逻辑
- 影响：配置语义与运行时行为不一致，容易让后续使用者误判系统能力边界。

## 详细内容

### 高优先级问题

1. 入口未装配真实能力，部署后不会对外提供 `POST /v1/chat/completions`。
2. SSE 被整包缓存，违反“流式透传”的功能承诺。
3. `Retry-After` 合约未兑现，限流恢复策略错误。
4. 上游网络故障不会进入冷却，跨请求容灾能力不足。

### 中优先级问题

1. `fallback_to_body_hash` 仍未实现，和示例配置不一致。
2. panic 恢复响应走 `http.Error`，返回结构与其他 OAI 风格错误不一致。
3. `SessionsActive` 指标没有真实来源，当前值会长期失真。

## 建议

1. 先补真实 bootstrap，把配置加载、handler 装配、metrics 暴露、graceful shutdown 串起来。
2. 重写流式路径为边读边写，并在透传过程中仅做最小 usage 窥探。
3. 把 `Retry-After` 接到 `CooldownTracker.MarkCoolingWithRetryAfter(...)`。
4. 对 transport error 也做失败上报和冷却，并补对应测试。
5. 对尚未接通的配置项，要么尽快实现，要么先从示例配置和结构体中移除，避免“假能力”。

## 验证记录

- `go test ./...` 通过
- `go vet ./...` 通过

## 未覆盖项

- 未做真实高并发压测
- 未验证超长 SSE 输出的实时首 token 行为，只基于实现阅读判断
- 未验证最终可执行文件的生产部署路径，因为当前 `main` 尚未接入真实装配
