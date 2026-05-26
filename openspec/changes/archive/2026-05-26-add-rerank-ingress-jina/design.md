## Context

当前 `llm-gateway` 已在 Phase 1 完成 chat 与 embeddings 两条 ingress，组织形式：`auth -> catalog -> selector(cooldown) -> azure_openai adapter -> 响应透传 / SSE 透传`。bootstrap 装配层是**单 adapter** 形态（`adapter := azureopenai.NewAdapter(...)`），chat 与 embeddings handler 都直接持有这一个 adapter。

RAG 链路普遍需要 rerank 把召回结果按 query 相关性重排。OpenAI 公开 HTTP 契约**没有** rerank 标准端点；业界存在一个由 Cohere 推动、Voyage / Jina / DashScope / 阿里 GTE-Rerank 等多家逐步对齐的事实风格（请求侧 `model`/`query`/`documents`/`top_n`/`return_documents`，响应侧 `results[].index`/`relevance_score`），但各家在边缘字段上仍有差异——例如 Cohere 官方目前主推 `/v2/rerank`，Jina `/v1/rerank` 的 OpenAPI 与 Cohere v1 也并非严格同构。Phase 1 唯一上游 `azure_openai` **不提供** rerank API，因此引入 rerank 必然伴随引入第二个 provider——本次首发选 Jina。

为避免把"事实风格"误说成"严格同构契约"，本次对外口径采用 **Jina-first, Cohere-like**：以首发 provider Jina 的 `/v1/rerank` 真实契约为强承诺字段；其余字段属于"业界共性形状"，由调用方负责自洽透传，网关不为某家具体方言背书。

约束沿袭 Phase 1：

- 不引入 gin / cobra / 新依赖
- 标准库优先，沿用 `net/http` + `ServeMux`
- 不为未来 provider 提前抽象 IR
- 请求字段尽量透传，不做白名单校验
- 错误体沿用 `httpx.WriteOAIError` 形状

## Goals / Non-Goals

**Goals:**

- 暴露 `POST /v1/rerank`，对外契约采用 Jina-first, Cohere-like 形状（以首发 provider Jina `/v1/rerank` 真实契约为强承诺字段；形状贴近 Cohere / Voyage / Jina 等家共性事实风格，但不宣称与任何一家完全同构）。
- 引入 `jina` provider 作为首发唯一 rerank 上游。
- 把 bootstrap 装配层从"单 adapter"升级为"按 ProviderKind 分发"，为后续 provider 接入打好地基。
- 三个 handler（chat / embeddings / rerank）持有同一份 adapter map，按 `target.Deployment.Provider` 查表，链路其它部分不变。
- 启动期校验：任一 `deployment.provider` 必须在 adapter map 里有对应实现，否则 Build 失败并明确指出 provider 名。
- 复用现有 auth、catalog、selector、cooldown、observe、配置加载链路；不为 rerank 引入专属配置项。
- 单元 / 集成测试覆盖：鉴权、模型授权、family / capability 校验、Jina 上游路径与 `model` 替换、429 冷却与切节点、错误透传、跨 provider 装配。

**Non-Goals:**

- 不接入第二个 rerank provider（Voyage / Cohere / 本地 BGE 等留待后续 change）。
- 不实现 Anthropic provider / messages ingress。
- 不实现 sticky session、body-hash fallback、SSE（rerank 无对话状态、非流式）。
- 不引入 family 维度的 Prometheus 标签（继承 embeddings 决策；如出现仪表盘混淆再做）。
- 不做 token 估算 / 切分、结果缓存、document 切分、跨 provider 同 alias 兜底。
- 不引入新顶层配置字段；仅在 `models[]` / `deployments[]` 中增条目。

## Decisions

### D1 对外契约：Jina-first, Cohere-like

**选择**：网关 `POST /v1/rerank` 以首发 provider Jina 的 `/v1/rerank` 真实契约为**强承诺字段**：

- 入参强承诺：`model`（必填，由网关强校验）、`query`、`documents`（string[] 或 `{text}[]`）、`top_n?`、`return_documents?`
- 出参强承诺：`results[].index`、`results[].relevance_score`、`results[].document?`、`usage.total_tokens?`
- 其余业界共性字段（Cohere / Voyage 等家可能存在的方言）由调用方自负其责透明透传到上游，网关不为某家方言背书、不在文档/spec 中列示

**理由**：

- OpenAI 公开 HTTP 契约**没有** rerank 端点，对外形状必须在业界事实风格中择一。
- Cohere 当前官方主推 `/v2/rerank`，再写"Cohere `/v1/rerank` 同构"既绑死过时形状又会与首发 provider Jina 的真实契约产生细微偏差，**口径过满**。
- Jina-first 的好处：强承诺字段对应首发 provider 真能跑通的字段，调用方按文档调用必然成立；后续若接入 Voyage / 本地 BGE 等 provider，再在 spec 增量层面补齐对应 provider 的字段承诺即可。

**替代方案**：

- A. "Cohere `/v1/rerank` 完全同构"：过满承诺，且 Cohere v1 已非官方主推；文档与首发实测会很快漂移。
- B. 自定义 OpenAI 风格契约：OpenAI 本身无 rerank API，强行"对齐"全凭主观，后期与社区 SDK 不互通。
- C. 自定义 gateway native 形状：放弃事实风格，客户端零迁移成本归零，无收益。

### D2 新增 `EndpointRerank = "rerank"` family

**选择**：扩展 `internal/catalog/model.go` 的 `EndpointFamily` 枚举。

**理由**：

- 协议层面 rerank 与 chat / embeddings / responses 不同；deployment capability 校验、handler 分发都需要按 family 区分。
- 与 embeddings 引入 `EndpointEmbeddings` 走同一模式，保持一致性。

### D3 新增 `ProviderJina = "jina"` provider kind

**选择**：扩展 `internal/catalog/model.go` 的 `ProviderKind` 枚举。

**理由**：

- Catalog 早已预留 `ProviderAnthropic`，说明多 provider 是预期方向；Jina 加入是自然延伸。
- `Deployment.Provider` 已是 `ProviderKind` 字段，配置和注册表无需改结构。

### D4 ingress 包按"对外协议族"切分：新建 `internal/ingress/cohere/`

**选择**：

```
internal/ingress/
├── oai/      # OpenAI 兼容族：chat/completions、embeddings
└── cohere/   # 新增：Cohere-like 族（Jina-first 首发）：rerank
```

**理由**：

- 包名应当诚实地反映**对外协议形状**而不是上游 provider。rerank 走 Cohere 形状不是 OpenAI 形状，硬塞进 `oai/` 会误导后续维护者。
- 与 `internal/provider/azureopenai/` / `jina/` 的命名维度一致（按"协议来源"分包）。

**替代方案**：

- A. 全部塞进 `internal/ingress/oai/`：包名说谎、违反 SOLID。
- B. 直接按 family 分包（`internal/ingress/rerank/`）：与 `oai/` 不同维度，混搭命名混乱。

### D5 `internal/provider/jina/` 与 `azureopenai/` 平级、互不依赖

**选择**：新建 `internal/provider/jina/adapter.go`，**不**复用 `azureopenai` 包的任何 helper（如 `replaceModel` / `parseRetryAfter` / `handleNonStream` 等），即使形状相同也复制一份。

**理由**：

- provider 包是各上游契约的边界，包之间共享代码会让其中一方变更影响另一方，违反"边界隔离"。
- 复制的样板代码量约 30 行，工程成本远低于"将来某次只想改 jina 时担心碰坏 azureopenai"的成本。
- 若未来证明确有 3+ provider 都用同形样板，再抽 `internal/provider/common.go`（届时 YAGNI 已经不成立）。

**替代方案**：

- A. `jina` 包 import `azureopenai` 的 helper：违反"边界隔离"。
- B. 提前抽 `internal/provider/common.go`：YAGNI，当前只有 2 个 provider，且形状是否会"长得一样"是猜测。

### D6 bootstrap 装配层升级为 `map[ProviderKind]Adapter`

**选择**：

```go
adapters := map[catalog.ProviderKind]provider.Adapter{
    catalog.ProviderAzureOpenAI: azureopenai.NewAdapter(&http.Client{}),
    catalog.ProviderJina:        jina.NewAdapter(&http.Client{}),
}
```

三个 handler（chat / embeddings / rerank）持有同一份 `Adapters map[ProviderKind]provider.Adapter` 字段，执行时按 `target.Deployment.Provider` 查表。

**理由**：

- "单 adapter 注入"是 Phase 1 限定的简化形态，本就在引入第二个 provider 时要还的债。一次性还掉是最自然的破冰节奏。
- 不引入新接口，仍是 `provider.Adapter`；handler 行内 lookup 透明、无新抽象层。
- 取不到 adapter 表示装配错误，已在启动期校验，运行时返回 `502 upstream_error` 是最后一道防御。

**替代方案**：

- A. 拆 2 个 OpenSpec change（先重构后加 jina）：抽象本身无外部行为变化，单独 change 验证力度低；总周期更长。brainstorming 阶段已否决。
- B. 引入 `AdapterRegistry` 类型：当前 map 已经足够，封装无收益。

### D7 启动期校验 `deployment.provider` 必须有实现

**选择**：`bootstrap.Build` 在装配 adapter map 后，遍历 `cfg.Deployments`，断言每个 `dep.Provider` 都在 map 中；缺失则返回错误并明确指出 provider 名与 deployment ID。

**理由**：

- 把"配置写了未接入 provider"的失败时机从运行时 502 提前到启动失败，运维体验更好。
- 校验逻辑放在 `bootstrap` 而不是 `config.Validate`，因为"哪些 ProviderKind 有实现"是**装配期事实**，不是配置语义。`config` 包不应依赖具体 provider 列表。

### D7.1 chat handler 同步补 family / capability 校验

**选择**：本 change 顺手让 `internal/ingress/oai/chat_handler.go` 与 embeddings handler 对齐——在解析 `model` alias 后：

1. 断言 `model.EndpointFamilies` 包含 `EndpointChatCompletions`，否则返回 `404 model_not_found`
2. 用 `filterByCapability("chat_completions")` 过滤 `Registry.GetDeployments(...)` 的结果，过滤后为空则返回 `503 no_available_deployment`

**理由**：

- 引入 adapter map 后，`provider: jina` 的 deployment 若被错配到 chat alias 下，会进入 `selector.Select` 拿到 jina deployment、然后由 `Adapters[jina].Execute` 用 `Family=EndpointChatCompletions` 调用——jina adapter 的 `pathForFamily` 会返回 error，handler 走重试链路最终回 `502 upstream_error`。这种"启动期看不出来、运行时全部 502"的故障模式与 embeddings 启动后正常运行形成不一致体验。
- 让三个 handler 在 family / capability 校验上对齐，是把"capability 设计"贯彻到位的最后一步，**不属于扩展范围**，属于 embeddings 已经留下的对齐债。
- 这层校验对原有 chat 行为完全兼容：现有 example 配置里 chat 模型都已经声明 `endpoint_families: ["chat_completions"]` 与 `capabilities: ["chat_completions", "streaming"]`，新加的校验只会拦掉错配场景。

**替代方案**：

- A. 仅在 bootstrap 加 provider/family 兼容性校验（如 `deployment.Provider == jina && capabilities 含 chat_completions` 直接报错）：把"哪个 provider 支持哪些 family"的知识耦合进 bootstrap，未来加 provider 都要回来改 bootstrap，违反开闭原则。
- B. 不动 chat handler，让运行时 502 兜底：与 embeddings 体验不一致，故障定位成本高。

### D8 Handler 主体与 `EmbeddingsHandler` 同构

**选择**：`internal/ingress/cohere/rerank_handler.go` 复用 embeddings handler 的全部流程：Content-Type 校验、Bearer 鉴权、`ParseRerankBody`（仅提取 `model`）、`Caller.CanAccess`、family 校验、`filterByCapability("rerank")`、重试循环、`writeResult`。差异仅在 family 名、解析函数名、包名。

**理由**：

- 重试 / 冷却 / `excludeIDs` / `Retry-After` 语义在 rerank 与 embeddings 之间完全一致。
- 不引入 sticky / session / body hash（rerank 无对话状态）。
- 不引入流式分支（Jina rerank 是非流式）。

### D9 `replaceModel` 与 body 透传策略

**选择**：Jina adapter 用 `json.Unmarshal → map → Marshal` 替换 body 中 `model` 字段为 `dep.UpstreamModel`，其余字段透传。若 body 不是合法 JSON，**不报错原样透传**，让上游回 400。

**理由**：

- 与 `azureopenai.replaceModel` 行为一致，调用方期望可控。
- 字段透传符合 CLAUDE.md 8.4 "对未知字段尽量保持透传"。
- 不在网关侧做 `documents` 长度 / `query` 必填 / token 上限校验（YAGNI），由上游错误透传。

### D9.1 网关请求体校验范围只到 `model`

**选择**：`ParseRerankBody` 仅强校验 `model` 字段（缺失 / 空字符串 / 非 string 类型返回 `400 invalid_request`）；`query`、`documents`、`top_n`、`return_documents` 等业务字段全部透传到上游，由上游 Jina 做业务校验并透传上游错误。

**理由**：

- 与 embeddings ingress 的 `ParseEmbeddingsBody` 策略一致：网关只解析"路由 + 鉴权 + 观测必需"的字段。
- CLAUDE.md 8.4 明确"不对请求体做过度的字段白名单校验"。
- 各 rerank provider 对 `query` / `documents` 的允许形态有细微差异（Jina 允许 documents 为 `{text}[]`，部分 provider 仅允许 string[]），网关在 ingress 层做白名单等同于把"provider 方言"耦合进 ingress 层，违反边界。
- 缺 `query` / `documents` 时上游会回 400 业务错误，网关透传——调用方拿到的错误指向真实原因（业务字段缺失），比网关自己造一套同样语义的 400 更准确。

**替代方案**：

- A. 网关强校验 `query` / `documents`：需要在 ingress 层维护"哪个 provider 允许什么形态"，未来加 provider 会持续修改 parser；与 ingress 与 provider 解耦的设计原则相悖。
- B. 网关 only 校验 `query` 不校验 `documents`：折中无意义，反而让 spec 显得"打补丁"。

### D10 Usage 字段映射：`PromptTokens = total_tokens`

**选择**：Jina rerank 响应仅返回 `usage.total_tokens`。adapter 解析后写入：

```go
Usage{
    PromptTokens:     total_tokens,
    CompletionTokens: 0,
    TotalTokens:      total_tokens,
}
```

**理由**：

- 让 `TokensPrompt{model, deployment}` 在 rerank 维度有数可看，否则该指标在 rerank 行下为 0，丧失观测意义。
- "rerank 没有 prompt 概念"的语义偏差，由仪表盘文档或后续 family 维度指标解决；现阶段以可观测优先。

**替代方案**：

- A. 不填写 Usage，`TokensPrompt` 在 rerank 上为 0：丢失字段信息。
- B. 引入 `RerankUsage` 类型 / family 维度指标：YAGNI，下一次仪表盘改造时再做。

### D11 错误体沿用 OAI 风格 `{error: {code, message}}`

**选择**：rerank handler 仍调用 `internal/shared/httpx.WriteOAIError`。状态码语义：401 / 403 / 415 / 413 / 400 / 404 / 503 / 502 与 embeddings 一致。

**理由**：

- 网关错误体在 chat / embeddings 上已稳定，统一格式利于客户端错误处理。
- Cohere 错误形状与 OAI 形状差异小（都是 JSON 含 error message），调用方无需特殊处理。
- 上游 4xx / 5xx 业务错误**透传** body，不做改写。

### D12 Routing 策略字段在 rerank 模型下被忽略

**选择**：handler 不读 `model.Routing.StickyHeader / FallbackToBodyHash / SessionTTL`。配置 schema 兼容性保留——rerank 模型可继续写这些字段（被忽略），不强制移除。

**理由**：

- 与 embeddings D7 决策一致：强制移除会让 `Model` 结构按 family 分裂，YAGNI。
- 配置示例用注释明示"rerank 不使用 sticky / body hash / session_ttl"。

### D13 Jina 上游 URL：`{base_url}/rerank`

**选择**：`base_url` 标准值 `https://api.jina.ai/v1/`，adapter 拼出 `https://api.jina.ai/v1/rerank`。鉴权头 `Authorization: Bearer <api_key>`。

**理由**：

- 与 Jina 官方契约一致；`base_url` 写到 deployment 上方便切私有部署 / 替换为兼容服务（如 Jina 兼容的代理）。
- 不在 adapter 里硬编码 `api.jina.ai`，避免后续场景被绑死。

## Risks / Trade-offs

- **[风险] 各家 rerank 服务的边缘字段（如 `documents` 是否允许 `{text}[]` 对象形式、`return_documents` 默认值、Cohere v2 引入的 `max_tokens_per_doc` / Cohere v1 历史的 `max_chunks_per_doc`、过滤参数等）并不统一，调用方按"业界 rerank"印象写出来的字段未必被 Jina 识别**
  → 网关只强校验 `model`、其余全字段透传——Jina 不识别某字段时按 4xx 透传，调用方自行调整；网关不为任何家方言背书，避免随上游版本迭代回写 ingress。
- **[风险] Jina API key 可能因配额耗尽返回 402 / 403 而非 429**
  → 402 / 403 不在默认 `retry_statuses` 中，按"不可重试"原状态码透传。若运维希望 402 也参与切节点，自行加入配置（不在本次范围）。
- **[风险] 同一 alias 仅绑定单一 provider，无跨 provider 兜底**
  → Phase 1 现状如此，首发不引入；后续真有需求时再考虑 alias 跨 provider 路由。
- **[权衡] `provider.Usage.PromptTokens` 在 rerank 维度承载 `total_tokens`，仪表盘上可能误以为 rerank 有 prompt 概念**
  → 文档注释 + 后续以 family 维度指标解决。当下"有数"优先于"语义干净"。
- **[权衡] Jina adapter 复制 30 行 azureopenai 形状的样板（`replaceModel`、`parseRetryAfter`、`handleNonStream`）**
  → 选择不抽象。第 3 个 provider 出现且形状一致时再合并到 `provider/common.go`。
- **[权衡] bootstrap adapter map 改造影响 chat / embeddings 两个已稳定的 handler**
  → 改动范围控制在"字段类型从 `Adapter` 改为 `map[ProviderKind]Adapter` + 调用处行内 lookup"，单测覆盖到位即可控；CI 应跑全量。
- **[风险] rerank 响应体可能很大（带 `documents` 回显时，每个 document 完整内容都会回传）**
  → 当前不做响应体大小限制；如出现内存压力再加。

## Migration Plan

1. 合入代码后，运维新增 Jina rerank deployment + model 配置，并把 `JINA_API_KEY` 环境变量注入到运行时。
2. `auth.keys[].allow_models` 中追加对应 alias 才能让 key 访问该模型。
3. 旧 chat / embeddings 配置无需改动；bootstrap 装配层升级对外行为透明。
4. 启动期若有 deployment 写了未实现的 `provider`，进程会立刻退出并打印明确错误，避免运行时静默 502。
5. 回滚：仅回退 `mux.Handle("POST /v1/rerank", ...)` 注册即可让 ingress 失效；adapter map 改造已与现有 handler 兼容，无需整体回退。

## Open Questions

- 是否需要在 health check 中加 Jina 上游探活？
  - 倾向：否。Phase 1 / Phase 2 早期均不引入主动探活；fail-closed 由请求时 cooldown 兜底。
- 是否在 metrics 中加 family 维度标签？
  - 倾向：否。本次继承 embeddings 决策。等仪表盘真出现混淆再以单独 change 处理（届时同步覆盖 chat / embeddings）。
- 是否在 handler 校验 `documents` 数组长度上限？
  - 倾向：否。透传由上游回 4xx；网关不维护跨 provider 的业务上限知识。
- `body.max_size` 是否对 rerank 需要单独上限？
  - 倾向：否。rerank 请求体通常远小于 chat 的 prompt，复用 10MB 上限充分。
