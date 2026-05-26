## Why

RAG 链路普遍需要 rerank 把召回结果按 query 相关性重排，业务侧目前直连第三方 rerank 服务，绕开了网关的鉴权、模型授权、路由、冷却与可观测能力。同时，本网关 Phase 1 只承载 Azure OpenAI 一个上游 provider，bootstrap 装配层是单 adapter 形态——这层简化形态在引入第二个 provider 时本就要还。借这次 rerank 接入，把"多 provider 分发"和"非 OpenAI 标准端点族"两条 Phase 2 必经路径一起打磨清楚。

## What Changes

- 新增 ingress：`POST /v1/rerank`，对外契约采用 **Jina-first, Cohere-like** 形状：网关首发以 Jina `/v1/rerank` 真实可跑通的请求/响应字段为准（`model`、`query`、`documents`、`top_n`、`return_documents`、`usage.total_tokens` 等），形状贴近业界事实风格（Cohere / Voyage / Jina / DashScope 此类 rerank 服务的共性字段）。原因：OpenAI 没有 rerank 标准端点；Cohere 官方当前主推 `/v2/rerank`，不再以 `/v1/rerank` 为长期承诺；强行宣称"与 Cohere `/v1/rerank` 完全同构"既会绑死过时形状、又会与首发 provider Jina 的真实契约产生细微差异。
- 新增 endpoint family：`rerank`，允许在 `Model.endpoint_families` 中声明，并参与鉴权、模型授权与 deployment 选择。
- 新增 provider：`jina`（首发唯一 rerank provider）。`internal/provider/jina/adapter.go` 与 `azureopenai/` 平级、互不依赖；上游目标 `https://api.jina.ai/v1/rerank`，仅替换 body 中 `model` 为 `dep.upstream_model` 后透传。
- ingress 包结构：新增 `internal/ingress/cohere/`（与 `oai/` 平级，按"对外协议族"分包，命名诚实地反映对外形状）。
- Bootstrap 装配层改造：`Adapter` 字段从单例改为 `map[catalog.ProviderKind]provider.Adapter`；chat / embeddings / rerank 三个 handler 持有同一份 map，调用时按 `target.Deployment.Provider` 查表。
- 启动期校验：任一 `deployment.provider` 必须在 adapter map 中有对应实现，否则 `Build` 失败并明确指出 provider 名（避免运行时 502）。
- Rerank 不支持流式、不参与 sticky session（与 embeddings 同模式）；handler 主体与 `EmbeddingsHandler` 同构。
- 复用 selector / cooldown / 重试链路、`auth.KeyValidator`、`provider.Usage`、`observe.Metrics` 全套指标，不引入新维度。
- 配置层不引入新顶层字段；通过 `endpoint_families: ["rerank"]` + `capabilities: ["rerank"]` + `provider: jina` 声明。
- 错误体：沿用 `httpx.WriteOAIError` 同一套 `{error: {code, message}}`，不为 rerank 单造一套错误形状。
- 请求体校验范围：网关仅强校验 `model` 字段（缺失或为空返回 `400 invalid_request`）；`query` / `documents` 等业务必填字段由上游 Jina 校验并透传上游错误。这与 embeddings ingress 的"仅解析路由必需字段"策略一致，遵循 CLAUDE.md 8.4 "不对请求体做过度的字段白名单校验"。
- 顺手收敛 chat handler 的 family/capability 校验：embeddings handler 已经做 `modelSupportsFamily` + `filterByCapability` 双层校验；chat handler 在引入 adapter map 后必须同步加上对应校验，避免 `provider: jina` 的 deployment 被错配到 chat model 时退化为运行时 502。

## Capabilities

### New Capabilities
- `rerank-ingress`：`POST /v1/rerank` 入口、`rerank` endpoint family、`jina` provider adapter、bootstrap 多 provider 装配，以及与现有鉴权/路由/冷却/指标链路的集成。

### Modified Capabilities
<!-- 当前 openspec/specs/ 为空，无既有 spec 需要 delta -->

## Impact

- 代码：
  - `internal/catalog/model.go`：新增 `EndpointRerank = "rerank"`、`ProviderJina = "jina"` 常量。
  - `internal/provider/types.go`：保持不变（接口已足够通用）。
  - `internal/provider/jina/`（新增）：`adapter.go`、`adapter_test.go`。`pathForFamily` 仅映射 `EndpointRerank → "rerank"`；其他 family 返回 error。
  - `internal/ingress/cohere/`（新增）：`rerank_handler.go`、`rerank_handler_test.go`、`parse.go`、`parse_test.go`。`ParseRerankBody` 仅解析 `model`，其余透传。
  - `internal/ingress/oai/chat_handler.go` 与 `embeddings_handler.go`：`Adapter provider.Adapter` 字段改为 `Adapters map[catalog.ProviderKind]provider.Adapter`；调用处用 `target.Deployment.Provider` 查表。`chat_handler.go` 同时补 `modelSupportsFamily(EndpointChatCompletions)` 与 `filterByCapability("chat_completions")` 两层校验，与 embeddings handler 对齐。
  - `internal/app/bootstrap.go`：构建 adapter map，注入三个 handler；新增 provider 实现可用性校验。
  - `configs/config.example.yaml`：补充 jina rerank deployment 与 model 示例。
- 配置 / 运维：用户新增 rerank deployment 时 `provider: jina`、`base_url: "https://api.jina.ai/v1/"`、`upstream_model` 填 Jina rerank 模型名。`JINA_API_KEY` 走环境变量注入。
- 指标：复用 `RequestsTotal / RequestDuration / TokensPrompt / RetryTotal`。Jina rerank 响应只回 `usage.total_tokens`，映射为 `Usage.PromptTokens = total_tokens, TotalTokens = total_tokens, CompletionTokens = 0`，让 `TokensPrompt` 在 rerank 维度有数可看。
- 不影响：现有 chat / embeddings ingress 的对外行为、selector、cooldown、auth、session store、Azure OpenAI adapter。
- 不引入：新依赖、流式相关改动、Responses API、Anthropic provider、Entra ID 鉴权、family 维度的 Prometheus 标签、token 估算与切分、向量/结果缓存。
