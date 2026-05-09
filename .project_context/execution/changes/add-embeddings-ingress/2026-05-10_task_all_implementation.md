# 2026-05-10 add-embeddings-ingress 实现

## 任务目标

按 OpenSpec change `add-embeddings-ingress` 的 tasks.md 走完 1-6 全部任务组：在网关上新增 OpenAI 兼容的 `POST /v1/embeddings` 入口，复用现有 `azure_openai` provider，走 Azure 统一 `/openai/v1/embeddings` 路径，不引入流式与 sticky session。

## 执行步骤

### 1. catalog 与 provider 类型层
- `internal/catalog/model.go`：新增 `EndpointEmbeddings = "embeddings"` 常量。
- `internal/catalog/registry_test.go`：新增 `TestGetEmbeddingsModelAndDeployments`，并在共享 `testRegistry()` 中增加一个 `text-embedding-ada-002` alias 与两个 `embeddings` deployment。

### 2. Azure adapter 多 family 分发
- `internal/provider/azureopenai/adapter.go`：抽出 `pathForFamily(family) (string, error)`，按 `inv.Family` 选择上游 path（`chat/completions` / `embeddings`），未知 family 返回错误且不发出 HTTP 请求。
- `internal/provider/azureopenai/adapter_test.go`：新增 3 个用例 — `TestAdapterEmbeddingsHitsEmbeddingsPath` / `TestAdapterEmbeddings429` / `TestAdapterUnknownFamilyDoesNotHitUpstream`。

### 3. ingress：embeddings handler
- `internal/ingress/oai/parse.go`：新增 `ParsedEmbeddingsRequest` 与 `ParseEmbeddingsBody`，仅消费 `model`，缺失 / 空字符串报错与 chat 一致；其余字段通过 `RawBody` 透传。
- `internal/ingress/oai/parse_test.go`：补 6 个用例（合法 / 数组 input / 缺 model / 空 model / Body 超限 / 非法 JSON）。
- `internal/ingress/oai/embeddings_handler.go`：新增 `EmbeddingsHandler`，不注入 `Sessions`，不读取 sticky header，不 body-hash。`shouldRetry`/`filterByCapability`/`modelSupportsFamily` 作为包级辅助函数；`writeResult` 写完整 JSON，不进流式分支。
- `internal/ingress/oai/embeddings_handler_test.go`：覆盖 spec 全部 scenario，包括 happy-path、缺 model、空 model、Content-Type 校验、body 超限、鉴权失败、模型未授权、family 不匹配、无具备能力的 deployment、capability 过滤、429 重试 + 冷却、网络错误冷却、不可重试 4xx 透传、`stream:true` 不进入 SSE、`X-Session-ID` 不写入 session store。

### 4. Bootstrap 与配置
- `internal/app/bootstrap.go`：注册 `POST /v1/embeddings`，复用同一个 `Adapter` / `Selector` / `Metrics`；中间件链通过新引入的 `wrap` 闭包统一包裹两个 handler，避免重复样板。
- `internal/app/bootstrap_test.go`：扩展 `testConfig` 增加 ada002 deployment；新增 `TestBuildHandler_Embeddings`（happy-path 集成）与 `TestBuildHandler_EmbeddingsRouteRegistered`（路由注册回归）。
- `configs/config.example.yaml`：增加 `text-embedding-ada-002` model 与 `azure-eastus-ada002` deployment 示例，并以注释提示 embeddings 不使用 sticky / body hash / session_ttl。

### 6. 验证
- `go vet ./...`：通过
- `go test ./...`：全量通过
- `golangci-lint run`：通过
- 端到端 curl smoke：用 Python mock 上游模拟 Azure，`POST /v1/embeddings` 返回 200，上游收到 path `/openai/v1/embeddings`，`model` 字段被替换为 `ada002-prod`，响应原样透传给客户端。
- `openspec validate add-embeddings-ingress`：通过（修复了一处 spec 文本未使用 SHALL/MUST 的问题）。

## 关键决策

- **不新建 EmbeddingsAdapter**：在现有 `azureopenai.Adapter` 内按 `inv.Family` 分发路径。鉴权、超时、Retry-After、错误处理逻辑全复用，避免 DRY 违规。
- **handler 独立成文件**：`embeddings_handler.go` 不注入 `Sessions`，砍掉流式 / sticky / body hash 三块代码。先复制再合并，等第三个家族（responses/messages）落地再考虑抽象。
- **capability 过滤前置**：handler 先把不具备 `embeddings` capability 的 deployment 过滤掉，selector 只看到干净的候选集；过滤后为空则直接 503 `no_available_deployment`。
- **复用 `provider.Usage`**：embeddings 响应只填 `prompt_tokens / total_tokens`，`CompletionTokens` 在指标维度恒为 0，可观测层可读、不影响现有 dashboard。
- **配置 schema 不分裂**：`Model.Routing` 在 embeddings 模型下被忽略而非禁止，保持 yaml 兼容；以注释告知运维。

## 结果总结

- 4 个 OpenSpec artifact 全部 done，change 实施完成且 `openspec validate` 通过。
- 全仓 `go vet` / `go test` / `golangci-lint` 全部通过。
- 端到端 smoke 在 mock 上游下证明请求路径、`model` 替换、响应透传均符合契约。
- 现网接入：运维只需把示例配置中的 `azure-eastus-ada002` 改为真实 deployment 名，并在 key 的 `allow_models` 中加入对应 alias。
