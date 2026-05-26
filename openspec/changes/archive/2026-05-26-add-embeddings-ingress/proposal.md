## Why

当前网关只暴露 `POST /v1/chat/completions`，业务侧已有 RAG / 向量召回场景需要 embedding 能力，但仍直连 Azure。这导致鉴权、配额、模型路由、429 冷却、可观测能力被旁路。Azure OpenAI 在统一 `/openai/v1/embeddings` 路径下已正式支持 embeddings（已用 `text-embedding-ada-002` 实测通过），与现有 chat 路径同源，是接入的最佳时机。

## What Changes

- 新增 ingress：`POST /v1/embeddings`，与 OpenAI 公开 HTTP 契约对齐，仅解析路由必需字段（`model`），其余字段透明透传。
- 新增 endpoint family：`embeddings`，允许在 `Model.endpoint_families` 中声明，并参与鉴权、模型授权与 deployment 选择。
- `azure_openai` provider adapter 按 `Invocation.Family` 选择上游 path（`chat/completions` 或 `embeddings`），其它逻辑（鉴权、`replaceModel`、超时、Retry-After、错误传递）全部复用。
- Embeddings 不支持流式、不参与 sticky session（业务无对话状态）；handler 比 chat 简单：无 SSE、无 `X-Session-ID`、无 body-hash fallback。
- `provider.Usage` 字段语义保留，但 embeddings 响应只填充 `prompt_tokens` 与 `total_tokens`，`completion_tokens` 维持 0。
- 配置层不引入新顶层字段。新增 deployment 时通过 `endpoint_families: ["embeddings"]` + `capabilities: ["embeddings"]` 声明。
- 复用 selector / cooldown / 重试链路，`429`、可重试 5xx、网络错误均按现有策略冷却并切换 deployment。

## Capabilities

### New Capabilities
- `embeddings-ingress`: `POST /v1/embeddings` 入口、`embeddings` endpoint family、Azure adapter 多 family 分发，以及与现有鉴权/路由/冷却/指标链路的集成。

### Modified Capabilities
<!-- 当前 openspec/specs/ 为空，无既有 spec 需要 delta -->

## Impact

- 代码：
  - `internal/catalog/model.go`：新增 `EndpointEmbeddings` 常量。
  - `internal/provider/azureopenai/adapter.go`：基于 `inv.Family` 选择 path；非流式分支复用，移除流式可能性。
  - `internal/ingress/oai/embeddings_handler.go`（新增）：独立 handler，无流式 / 无 sticky。
  - `internal/ingress/oai/parse.go`：抽出可复用的 `model` 字段解析；或新增轻量 `ParseEmbeddingsBody`。
  - `internal/app/bootstrap.go`：注册 `/v1/embeddings` 路由。
  - `configs/config.example.yaml`：补充 embeddings 模型与 deployment 示例。
- 配置 / 运维：用户新增 embedding deployment 时，`base_url` 与 chat 同源（`https://{resource}.openai.azure.com/openai/v1/`），仅区别在 `upstream_model` 是 embedding 部署名。
- 指标：复用 `RequestsTotal / RequestDuration / TokensPrompt`；`TokensCompletion` 在 embeddings 维度恒为 0（可接受，无须新增指标）。
- 不影响：现有 chat ingress、selector、cooldown、auth、session store。
- 不引入：新依赖、流式相关改动、Responses API、Anthropic 入口、Entra ID 鉴权。
