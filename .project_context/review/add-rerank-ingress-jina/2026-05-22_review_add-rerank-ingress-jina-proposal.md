# Review Add Rerank Ingress Jina Proposal

## 审查范围

- OpenSpec change: `openspec/changes/add-rerank-ingress-jina/`
- 审查对象：
  - `proposal.md`
  - `design.md`
  - `tasks.md`
  - `specs/rerank-ingress/spec.md`
- 代码对照范围：
  - `internal/catalog/`
  - `internal/provider/`
  - `internal/ingress/oai/`
  - `internal/app/bootstrap.go`
  - `internal/observe/`
- 外部契约核对：
  - Jina API OpenAPI Schema: `https://api.jina.ai/openapi.json`
  - Jina API Docs: `https://api.jina.ai/scalar`
  - Cohere Rerank Reference: `https://docs.cohere.com/reference/rerank`

## 结论

**提案方向可以，但建议先修正文档口径后再进入实现。**

该 change 的总体路线与当前 `llm-gateway` 架构匹配：现有 `provider.Adapter` 接口已经能承载非流式 rerank 调用；`catalog.Deployment.Provider` 已经是 provider 分发所需字段；`EmbeddingsHandler` 也提供了 rerank handler 可复用的非流式、非 sticky 模板。

当前主要问题不是代码不可实现，而是提案把三个层次混在了一起：

1. 网关公开的 `/v1/rerank` 契约
2. Cohere-like rerank 业界形状
3. 首发 provider Jina 的真实 `/v1/rerank` 契约

如果直接实现，容易把 Jina 首发能力误写成“完整 Cohere `/v1/rerank` 同构”承诺。建议先把提案改成 **Jina-first, Cohere-like**，并明确网关只强校验 `model`，`query/documents` 由上游校验。

## 核心发现

### Finding 1: Cohere `/v1/rerank` 同构口径过满

- 证据：
  - `openspec/changes/add-rerank-ingress-jina/proposal.md:7`
  - `openspec/changes/add-rerank-ingress-jina/design.md:19`
  - `openspec/changes/add-rerank-ingress-jina/design.md:38-49`
  - `openspec/changes/add-rerank-ingress-jina/specs/rerank-ingress/spec.md:3-4`
- 当前提案多处写成 Cohere `/v1/rerank` 同构或市场事实标准。
- 但外部核对结果显示：
  - Jina 官方 OpenAPI 当前确认存在 `/v1/rerank`，并定义 `query/model/documents`、`usage.total_tokens` 等字段。
  - Cohere 当前参考页主推的是 `/v2/rerank`。
  - Jina OpenAPI 未把 `max_chunks_per_doc` 定义为首发 `/v1/rerank` 字段，提案将其列为公开透传字段示例容易制造误解。

判断：**需要修正，不阻塞方向，但阻塞直接实施。**

建议：

- 将公开描述改为：网关暴露 `POST /v1/rerank`，采用 Jina 首发可跑通的 Cohere-like rerank 形状。
- 明确非 Jina 字段只做透明透传，不代表首发 provider 必然接受。
- 避免继续写“Cohere `/v1/rerank` 完全同构”。

### Finding 2: spec 的 `query/documents` 必填要求与任务设计冲突

- 证据：
  - `openspec/changes/add-rerank-ingress-jina/specs/rerank-ingress/spec.md:4`
  - `openspec/changes/add-rerank-ingress-jina/specs/rerank-ingress/spec.md:6-8`
  - `openspec/changes/add-rerank-ingress-jina/proposal.md:32`
  - `openspec/changes/add-rerank-ingress-jina/design.md:144`
  - `openspec/changes/add-rerank-ingress-jina/tasks.md:25`
- spec 写请求体至少必须包含 `model` 与 `query`，合法场景还要求包含 `documents`。
- 但 proposal、design、tasks 都明确 `ParseRerankBody` 只解析 `model`，其余字段透传。
- 当前仓库规则也倾向只解析路由与观测必需字段，不做过度白名单校验。

判断：**需要二选一，否则实现与 spec 必然漂移。**

建议采用轻网关方案：

- 网关只强校验 `model`。
- `query/documents` 作为上游必填字段由 Jina 校验。
- spec 改为：请求体若缺 `model`，网关返回 `400 invalid_request`；若缺 `query/documents`，网关可透传到上游并透传上游错误。
- 若坚持网关强校验，则必须在 parser、scenario、tasks、tests 中补齐缺 `query` / 缺 `documents` 的 400 行为。

### Finding 3: 多 provider 启动校验只覆盖 provider 存在，不覆盖 provider/family 错配

- 证据：
  - `openspec/changes/add-rerank-ingress-jina/design.md:133-140`
  - `openspec/changes/add-rerank-ingress-jina/tasks.md:59-63`
  - `internal/ingress/oai/chat_handler.go:93-138`
  - `internal/ingress/oai/embeddings_handler.go:71-121`
  - `internal/app/bootstrap.go:86-119`
- 提案要求 `deployment.provider` 必须存在于 adapter map，这能挡住 `provider: anthropic` 这类未实现 provider。
- 但它挡不住 provider/family 错配，例如将 `provider: jina` deployment 配到 chat model 下。
- 当前 `EmbeddingsHandler` 已有 family 校验与 capability 过滤；`ChatHandler` 当前直接取 `allowed_deployments` 进入 selector，然后调用单 adapter。
- 引入 adapter map 后，如果 chat 仍不做 family/capability 过滤，配置错配会从启动期失败退化成请求时 502。

判断：**建议在本 change 一并收敛。**

建议：

- 至少给 chat handler 补 `EndpointChatCompletions` family 校验和 `chat_completions` capability 过滤，使 chat / embeddings / rerank 三个 handler 一致。
- 或者在 bootstrap 增加 provider 支持 family 的启动期校验。
- 优先推荐前者，因为它和 embeddings 既有模式一致，改动更局部。

## 详细内容

### 架构匹配性

当前提案的大部分实现点与现有代码匹配：

- `internal/provider/types.go` 的 `Invocation` 已包含 `Family/Header/Body/Stream/ModelAlias`，足够表达 rerank 调用。
- `provider.Result` 已包含 `StatusCode/Header/Body/Usage/RetryAfter`，足够承载 Jina 非流式响应。
- `provider.Usage` 已能承载 `usage.total_tokens` 映射，不需要新增专用 usage 类型。
- `internal/catalog/model.go` 已有 `EndpointFamily` 与 `ProviderKind` 枚举，新增 `EndpointRerank` 与 `ProviderJina` 是自然扩展。
- `internal/catalog/deployment.go` 已有 `Provider/BaseURL/UpstreamModel/APIKey/Capabilities/Timeout`，无需新增顶层配置结构。
- `internal/app/bootstrap.go` 当前确实是单 `azureopenai.NewAdapter` 注入 chat 与 embeddings，改成 `map[catalog.ProviderKind]provider.Adapter` 是引入第二 provider 时应还的架构债。

### 可保留的设计决策

- 新增 `internal/provider/jina/`，与 `azureopenai/` 平级，避免 provider 包互相 import。
- Rerank 不做 sticky session，不读 `X-Session-ID`，不走 body hash。
- Rerank 不支持 streaming，沿用 embeddings 的非流式处理模型。
- 错误体沿用 `httpx.WriteOAIError`，上游业务错误 body 保持透传。
- 不新增 family 维度 Prometheus label，先复用现有 `RequestsTotal / RequestDuration / TokensPrompt / RetryTotal`。
- Jina `usage.total_tokens` 映射到 `Usage.PromptTokens` 与 `Usage.TotalTokens`，作为现阶段可观测性折中。

### 需要同步调整的任务建议

建议在 `tasks.md` 中补充或调整：

1. 修正 `ParseRerankBody` 任务描述：只解析并强校验 `model`；`query/documents` 不由网关强校验。
2. 删除或改写 `max_chunks_per_doc` 作为首发保证字段的描述，改为“未知字段透明透传”。
3. 增加 chat handler 的 family/capability 校验任务，避免多 provider 后 chat 路由错配。
4. 在 bootstrap 测试中加入 provider/family 错配用例，至少覆盖 `provider: jina` 不应被 chat 请求正常调用。
5. 在 docs/config 示例中明确：`jina-reranker-v2-base-multilingual` 是 Jina 首发 upstream model，不代表公开 alias 必须暴露 Jina 原始模型名。

## 验证记录

- `openspec validate add-rerank-ingress-jina --strict`：通过
- `openspec list --json`：确认 `add-rerank-ingress-jina` 为 active change，任务 0/23
- `openspec status --change add-rerank-ingress-jina --json`：proposal、design、specs、tasks 均为 done
- 外部契约核对：
  - `https://api.jina.ai/openapi.json`：确认 `/v1/rerank`、`usage.total_tokens`、`query/model/documents` 等 Jina 首发契约字段
  - `https://docs.cohere.com/reference/rerank`：确认 Cohere 当前参考页主推 `/v2/rerank`

## 最终判断

- 是否可继续：**可以，但先修提案口径**
- 是否建议直接实现：**不建议**
- 阻塞项：
  - Cohere `/v1/rerank` 同构表述过满
  - `query/documents` 必填校验与“只解析 model”任务冲突
  - 多 provider 后 provider/family 错配风险未被明确覆盖
- 修正后实施风险：**可控**
