## Context

当前 `llm-gateway` 是 Phase 1 MVP，已落地 chat 完整链路：`auth -> catalog -> selector(cooldown) -> azure_openai adapter -> SSE 透传`。代码组织遵循 net/http + package-oriented，强调 KISS / YAGNI。

业务侧需要在网关后接 embeddings 用于 RAG、向量召回、相似度搜索。已通过 curl 在 `https://{resource}.openai.azure.com/openai/v1/embeddings` 实测 `text-embedding-ada-002`，确认 Azure 在统一 v1 路径下与 OpenAI 公开契约一致：

```http
POST /openai/v1/embeddings
Content-Type: application/json
api-key: <key>           # 或 Authorization: Bearer <key>

{ "model": "<deployment-name>", "input": "..." | ["...", "..."] }
```

返回结构与 OpenAI 公开 `embeddings` 响应同构（`data[].embedding`、`usage.prompt_tokens` / `usage.total_tokens`，无 `completion_tokens`）。Azure 当前在 v1 路径下 **embeddings 仅支持 api-key 鉴权**（不含 Entra ID），但本网关不感知此差异（我们对上游统一用 `Authorization: Bearer <key>`，Azure v1 同时接受这种形式）。

约束：

- 不引入 gin / cobra / 新依赖
- 标准库优先，沿用 `net/http` + `ServeMux`
- 不为未来 provider 提前抽象 IR
- 字段尽量透传，不做白名单校验

## Goals / Non-Goals

**Goals**:

- 暴露 `POST /v1/embeddings`，与 OpenAI 公开契约一致。
- 复用现有 auth、catalog、selector、cooldown、observe、配置加载链路。
- Azure 上游仅扩展 path，不改鉴权与错误处理范式。
- 单元测试覆盖：鉴权、模型授权、解析、家族不匹配拒绝、429 冷却、上游路径 = `embeddings`、batch input、错误透传。

**Non-Goals**:

- 不实现批处理 API、不引入 `/embeddings` 之外的 OpenAI 周边 endpoint。
- 不实现 sticky session、body-hash fallback、SSE。
- 不引入新的 provider；Anthropic、Bedrock 等 embedding 接入留待后续 change。
- 不做 token 估算、token 切分、向量缓存、向量改写。
- 不引入新 Prometheus 指标维度（family 标签）；保持现有 4 个核心指标稳定。
- 不引入 Entra ID / aad 鉴权改动。

## Decisions

### D1 在现有 `azureopenai.Adapter` 上按 family 分支选 path，不新建 adapter

**选择**：在 `Execute` 内根据 `inv.Family` 选择路径：

```go
var path string
switch inv.Family {
case catalog.EndpointChatCompletions:
    path = "chat/completions"
case catalog.EndpointEmbeddings:
    path = "embeddings"
default:
    return nil, fmt.Errorf("azure_openai: unsupported family %q", inv.Family)
}
```

**理由**：

- 鉴权、`replaceModel`、超时、Retry-After、错误传递、状态码语义对两类家族完全一致，差异**只在 path 与是否走流式分支**。
- 拆成两个 adapter 会让 `Bootstrap` 同时持有两个实例，handler 还要分别注入，复杂度上升、无收益。
- 流式分支已经是 `if inv.Stream && status==200` 守卫；embeddings 永远 `Stream=false`，天然不进入。

**替代方案**：

- A. 新建 `azureopenai.EmbeddingsAdapter`：明确职责，但鉴权/超时/错误处理代码会复制一份，违反 DRY。
- B. 在 provider 层抽象 `pathFor(family) string` 接口：YAGNI，目前只有一个 provider。

### D2 新增 `EndpointEmbeddings = "embeddings"` 常量，不复用 `chat_completions`

**选择**：扩展 `internal/catalog/model.go` 的 `EndpointFamily` 枚举。

**理由**：

- OpenAI 协议层面 embeddings 是独立家族，不属于 chat/responses/messages。
- 鉴权、模型授权、deployment `capabilities` 校验都需要按家族区分（同一个 deployment 不会同时具备 chat 与 embedding 能力）。

### D3 Embeddings handler 独立成文件，不与 chat 共享

**选择**：新增 `internal/ingress/oai/embeddings_handler.go`。

**理由**：

- 没有流式、sticky、body hash、`X-Session-ID`，handler 主体能砍掉一半逻辑；硬塞回 `chat_handler.go` 反而要加分支。
- ingress 层是协议边界，独立 handler 让请求/响应链路更易读。
- 共享部分（鉴权、模型授权、注册表查找、selector 调用、重试循环、响应头白名单）可提炼到 `internal/ingress/oai/common.go` 或简单封装函数；先不抽象，先复制——若第三个家族进来再合并。

### D4 请求体解析：仅做必需字段提取

**选择**：新增 `ParseEmbeddingsBody`，只解析 `model`，原始 body 整体保存到 `RawBody` 用于透传到上游。

**理由**：

- CLAUDE.md 8.4 明确「不对请求体做过度的字段白名单校验」「只解析路由与观测必需字段」。
- `input` 字段我们不消费。后续若需要做 token 计数会另起 change。
- 缺 `model` 时返回 `400 invalid_request`，与 chat 一致。

### D5 复用 `provider.Usage`，不为 embeddings 新增类型

**选择**：保持 `provider.Usage{PromptTokens, CompletionTokens, TotalTokens, CachedTokens}`。

**理由**：

- embeddings 响应只填 `prompt_tokens`、`total_tokens`，反序列化后 `CompletionTokens=0` 是预期行为。
- 指标 `TokensCompletion` 标签在 embeddings 模型上恒为 0，可观测层可读、无误导。
- 引入 `EmbeddingsUsage` 反而要让 `Result.Usage` 改成 union 或 interface{}，得不偿失。

### D6 重试与冷却完全沿用 chat 的策略

**选择**：embeddings handler 调用 `Selector.Select` + `ReportFailure` 的方式与 chat 完全一致；`RetryConfig` 共用配置，不新增 embeddings 专属配置。

**理由**：

- 429 / 5xx 在两个家族行为一致；区分配置只会复杂化。
- `excludeIDs` 切节点 + `Retry-After` 冷却语义不变。

### D7 路由策略字段（sticky / body hash）在 embeddings 模型下被忽略

**选择**：handler 实现里**不读** `model.Routing.StickyHeader / FallbackToBodyHash / SessionTTL`。配置层不强制要求 embeddings 模型移除这些字段（保持 yaml schema 兼容）。

**理由**：

- 强制移除会让 `Model` 结构按 family 分裂，YAGNI。
- 用户在 example 配置里用注释明示「embeddings 不使用 sticky 字段」。

### D8 配置示例同时给出 chat 与 embeddings 的最小可用形态

**选择**：在 `configs/config.example.yaml` 增加：

```yaml
models:
  - alias: text-embedding-ada-002
    endpoint_families: ["embeddings"]
    allowed_deployments: ["azure-eastus-ada002"]
    routing:
      strategy: weighted_round_robin
      # embeddings 不使用 sticky / body hash / session_ttl

deployments:
  - id: azure-eastus-ada002
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "ada002-prod"
    api_key: "${AZURE_OPENAI_KEY_EASTUS}"
    weight: 1
    capabilities: ["embeddings"]
    cooldown: 60s
    max_fails: 5
    timeout: 30s
```

**理由**：让运维一眼看清 chat / embeddings deployment 的差别。

### D9 鉴权层不强制按 family 限制，模型授权语义不变

**选择**：`Caller.CanAccess(modelAlias)` 仍只基于 `allow_models` 列表做匹配，不按 family 切分配额。

**理由**：

- 当前没有「同一 alias 在不同家族下不同语义」的需求；alias 对家族是 1:N（通常 1:1）。
- 真要做家族级配额，应该和后续计费/配额一起做（明显的 YAGNI 时刻）。

### D10 注册表层做 family / capability 双向校验

**选择**：`Registry.GetDeployments(allowed)` 之后，handler 层再断言 `model.EndpointFamilies` 包含 `embeddings`，且每个候选 deployment 的 `capabilities` 包含 `embeddings`，否则返回 `503 no_available_deployment` 或 `404 model_not_found`（按现状判断）。具体实现可考虑：

- `Registry` 暴露一个 `EnsureFamily(model, family)` helper，返回错误更具体；或
- 仅在 deployment 过滤阶段移除不具备能力的 deployment。

倾向第二种：在 handler 中筛掉 `!hasCapability("embeddings")` 的 deployment，避免重复职责；空列表则报 503。

**理由**：与 chat 同构，错误体验稳定。

## Risks / Trade-offs

- **[风险] 字段未来扩展（如 `dimensions`、`encoding_format`、`user`）若 Azure 与 OpenAI 行为不同**
  → 当前透传策略可吸收 99% 差异；若出现 Azure 不支持的字段，按 4xx 透传给调用方，不在网关侧吞错。
- **[风险] `text-embedding-ada-002` 已被 OpenAI 标记为 legacy，未来切换到 `text-embedding-3-*` 时 deployment 名要换**
  → alias 与 deployment 解耦，已经具备低成本切换能力，不影响本设计。
- **[风险] embeddings 单批最大 2048 条 / 8192 tokens，超限会 400**
  → 不在网关层做切分（YAGNI）；调用方负责。错误透传即可。
- **[风险] `provider.Usage.CompletionTokens` 在 embeddings 维度恒为 0，可能误导仪表盘**
  → 文档说明；如果以后觉得吵，再以 family 维度切分指标。
- **[权衡] handler 复制了一部分 chat 的样板（鉴权、注册表查找、重试循环）**
  → 选择不抽象。等出现第三个家族（responses / messages）再做共享层。
- **[权衡] 不做 sticky session**
  → embeddings 无对话状态；sticky 的语义本身不适用。

## Migration Plan

1. 合入代码后，运维补充 `models[]` 与 `deployments[]` 配置，重启进程。
2. 旧 chat 配置无需改动。
3. 新增 deployment 上线前，运维用本仓库 `internal/ingress/oai/embeddings_handler_test.go` 的 fixture 自检请求路径。
4. 回滚：单独回退 ingress 路由注册即可（`/v1/embeddings` 的 mux 注册），其余代码无副作用。

## Open Questions

- 是否在 health check 中暴露 embeddings 上游探测？
  - 倾向：否。Phase 1 不引入主动探活；fail closed 由请求时冷却兜底。
- 是否需要在 `Caller.AllowedModels` 中增加 family 维度限制？
  - 倾向：否。等真有「同 key 仅可读 chat 不可读 embeddings」需求再做。
- 是否需要新增 `body.max_size` 的 embeddings 专属上限？
  - 倾向：否。embeddings 单批 2048 条 input 通常远小于 chat 的 prompt 体积，复用 10MB 上限充分。
