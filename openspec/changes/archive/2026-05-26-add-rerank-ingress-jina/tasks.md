## 1. Catalog 与 provider 类型层

- [x] 1.1 在 `internal/catalog/model.go` 新增 `EndpointRerank EndpointFamily = "rerank"` 与 `ProviderJina ProviderKind = "jina"` 常量
- [x] 1.2 [P] 在 `internal/catalog/registry_test.go` 增加用例：模型声明 `rerank` family 时正确返回 deployment 列表，且 `filterByCapability("rerank")` 行为正确 [Depends: 1.1]

## 2. Jina provider adapter（新 provider 包）

- [x] 2.1 新建 `internal/provider/jina/` 包，落地 `adapter.go`：
  - `Adapter` 类型与构造函数 `NewAdapter(*http.Client) *Adapter`
  - `Kind() ProviderKind` 返回 `ProviderJina`
  - 私有 `pathForFamily(family)` 仅识别 `EndpointRerank → "rerank"`，其他 family 返回明确错误
  - `Execute(ctx, dep, inv)`：拼 `{base_url}/rerank`、设置 `Authorization: Bearer <api_key>` 与 `Content-Type: application/json`、调用 `replaceModel(body, dep.UpstreamModel)` 后 POST、读取响应（仅非流式分支）、解析 `Retry-After`、从响应体提取 `usage.total_tokens` 映射到 `Usage{PromptTokens: total, TotalTokens: total}`
  - 私有 helper（`replaceModel` / `parseRetryAfter` / `handleNonStream` / `extractUsageFromBody`）独立实现，**不** import `internal/provider/azureopenai` [Depends: 1.1]
- [x] 2.2 [P] 新建 `internal/provider/jina/adapter_test.go`，覆盖：
  - 上游 path 为 `{base_url}/rerank`、`Authorization: Bearer <key>` header 被写入
  - body 中 `model` 字段被替换为 `dep.UpstreamModel`
  - body 不是合法 JSON 时原样透传不报错
  - `Retry-After: 60` 解析为 `Result.RetryAfter == 60`，非数字头解析为 0
  - 上游响应含 `usage.total_tokens` 时 `Result.Usage.PromptTokens == total_tokens` 且 `TotalTokens == total_tokens`
  - `Invocation.Family` 非 `rerank` 时返回错误且不发出 HTTP 请求
  - ctx 超时时返回错误 [Depends: 2.1]

## 3. Cohere ingress 层：rerank handler

- [x] 3.1 新建 `internal/ingress/cohere/parse.go`，提供 `ParseRerankBody(io.Reader, maxBodySize) (*ParsedRerankRequest, error)`，仅解析 `model` 字段，缺失或为空时返回 `ErrInvalidModel`，body 超限返回 `ErrBodyTooLarge`，非法 JSON 返回解析错误；`RawBody` 完整保留 [Depends: 1.1]
- [x] 3.2 [P] 新建 `internal/ingress/cohere/parse_test.go`：合法 / 缺 model / 空 model / Body 超限 / 非法 JSON / model 非 string 等用例 [Depends: 3.1]
- [x] 3.3 新建 `internal/ingress/cohere/handlers_common.go`（如有必要），复制或抽取 `oai/handlers_common.go` 中真正需要的少量共享 helper（响应头白名单、`shouldRetry`、`ValidateContentType`、`writeAuthError`）。优先「先复制再合并」原则——若复制量小于 30 行，直接复制，**不** import `internal/ingress/oai` 包
- [x] 3.4 新建 `internal/ingress/cohere/rerank_handler.go`，提供 `RerankHandler` 类型：
  - 字段对齐 embeddings：`Validator / Registry / Selector / Adapters map[catalog.ProviderKind]provider.Adapter / Metrics / MaxBodySize / RetryConfig`，**不**持有 `Sessions`
  - `ServeHTTP`：Content-Type 校验 → 鉴权 → 解析 → 模型授权 → 注册表查找 → 校验 alias 声明 `rerank` family → 过滤具备 `rerank` capability 的 deployment → 选 deployment → `Adapters[target.Deployment.Provider].Execute(...)`（`Family=EndpointRerank`, `Stream=false`） → 处理 429 / 重试 / 冷却 → 写响应
  - adapter map 中查不到对应 provider 时返回 `502 upstream_error`（最后一道防御）
  - 不读取 sticky header / 不做 body hash / 不写 session store / 不进入流式分支 [Depends: 1.1, 2.1, 3.1, 3.3]
- [x] 3.5 [P] 新建 `internal/ingress/cohere/rerank_handler_test.go`，覆盖 specs 中所有 scenario：
  - `200` 透传 body
  - 缺 `model` / 空 `model` / 非 JSON body
  - Content-Type 非 JSON
  - body 超限
  - 鉴权失败（401）/ 模型未授权（403）
  - alias 未注册 / alias 不支持 `rerank` family（均 404）
  - 无具备 `rerank` 能力的 deployment（503）
  - 部分 deployment 不具备能力时正确过滤
  - 上游 path 为 `/rerank`、`model` 替换为 `upstream_model`、`Authorization` 头被写入
  - 上游 429 触发冷却 + 切节点重试
  - 全部重试均 429 → 502
  - 网络错误触发冷却
  - 不可重试 4xx 透传
  - 请求带 `X-Session-ID` 时不写 session store
  - `usage.total_tokens` 被写入 `TokensPrompt` 指标 [Depends: 3.4]

## 4. Chat / Embeddings handler 适配 adapter map 与 family/capability 对齐

- [x] 4.1 修改 `internal/ingress/oai/chat_handler.go`：
  - `Adapter provider.Adapter` 字段改为 `Adapters map[catalog.ProviderKind]provider.Adapter`
  - 执行处用 `h.Adapters[target.Deployment.Provider].Execute(...)`；查不到对应 provider 时返回 `502 upstream_error`
  - 在解析 `model` alias 后增加 `modelSupportsFamily(model, EndpointChatCompletions)` 校验，不满足返回 `404 model_not_found` 且 NOT 走重试
  - 在拿到 `Registry.GetDeployments(...)` 结果后用 `filterByCapability(deps, "chat_completions")` 过滤；过滤后为空返回 `503 no_available_deployment`
  - `modelSupportsFamily` 与 `filterByCapability` 复用 embeddings handler 的实现（移到包级 helper 或直接复用包内导出函数，避免重复实现） [Depends: 1.1]
- [x] 4.2 修改 `internal/ingress/oai/embeddings_handler.go`：`Adapter` 字段与查表改造同 4.1 的前两条（family/capability 校验已存在，不需重做） [Depends: 1.1]
- [x] 4.3 [P] 更新 `internal/ingress/oai/chat_handler_test.go` 与 `chat_handler_integration_test.go`：
  - 所有 fixture 改用 `Adapters: map[catalog.ProviderKind]provider.Adapter{catalog.ProviderAzureOpenAI: <mockAdapter>}` 形态
  - 新增用例：alias 的 `endpoint_families` 不含 `chat_completions` 时返回 404
  - 新增用例：`allowed_deployments` 中所有 deployment 均不含 `chat_completions` capability 时返回 503
  - 新增用例：`allowed_deployments` 中部分 deployment 不含 capability 时仅在合格 deployment 上路由
  - 已有用例的行为断言保持不变 [Depends: 4.1]
- [x] 4.4 [P] 更新 `internal/ingress/oai/embeddings_handler_test.go`：仅适配 adapter map fixture，family/capability 已有测试覆盖不变 [Depends: 4.2]

## 5. Bootstrap：adapter map 装配、启动期校验、路由与配置

- [x] 5.1 修改 `internal/app/bootstrap.go`：
  - 用 `adapters := map[catalog.ProviderKind]provider.Adapter{ProviderAzureOpenAI: azureopenai.NewAdapter(...), ProviderJina: jina.NewAdapter(...)}` 替代单 adapter
  - 装配后遍历 `cfg.Deployments`，断言每个 `dep.Provider` 在 map 内；缺失则返回错误，错误信息 MUST 包含 deployment ID 与 provider 名
  - 三个 handler 都注入同一份 `adapters` map
  - 注册 `POST /v1/rerank` 路由到 `RerankHandler` [Depends: 1.1, 2.1, 3.4, 4.1, 4.2]
- [x] 5.2 [P] 更新 `internal/app/bootstrap_test.go`：
  - 路由注册回归（`/v1/rerank` 能被匹配）
  - happy path：含 `provider: jina` 的配置 Build 成功
  - 失败路径：含未实现 provider（如 `provider: anthropic`）的配置 Build 返回错误，错误信息含 provider 名与 deployment ID
  - 跨 provider 同进程集成：在同一 Build 出来的 handler 上分别请求 `/v1/chat/completions`、`/v1/embeddings`、`/v1/rerank`，验证各自命中正确 adapter（用 mock 上游 fixture）
  - 错配防御：构造一份配置——chat alias 的 `allowed_deployments` 指向 `provider: jina` 且 `capabilities: ["rerank"]` 的 deployment，对 `/v1/chat/completions` 发请求时 MUST 在 ingress 层被 capability 过滤拦掉，返回 `503 no_available_deployment` 而非命中 jina adapter [Depends: 5.1]
- [x] 5.3 [P] 更新 `configs/config.example.yaml`：
  - 新增 `models` 条目：alias `jina-reranker-v2`，`endpoint_families: ["rerank"]`，`allowed_deployments: ["jina-rerank-v2-default"]`，并 yaml 注释提示 rerank 不使用 sticky / body hash / session_ttl
  - 新增 `deployments` 条目：id `jina-rerank-v2-default`，`provider: jina`，`base_url: "https://api.jina.ai/v1/"`，`upstream_model: "jina-reranker-v2-base-multilingual"`，`api_key: "${JINA_API_KEY}"`，`capabilities: ["rerank"]`
  - 在 `auth.keys[0].allow_models` 加 `"jina-reranker-v2"` 让默认 key 可访问 [Depends: 1.1]

## 6. 文档与执行摘要

- [x] 6.1 在 `.project_context/execution/changes/add-rerank-ingress-jina/` 下，按完成节奏补充 `yyyy-MM-dd_task_<编号>_<描述>.md` 摘要（每个主要任务组完成时各一份）
- [x] 6.2 更新 `CLAUDE.md` 第 1 节 Phase 1 范围说明：将 `POST /v1/rerank` 加入已实现能力列表，并把"Phase 1 唯一 provider"改为反映 Jina 已接入（仅当本 change 完整通过验证后再改）

## 7. 验证

- [x] 7.1 `go vet ./...` 通过
- [x] 7.2 `go test ./...` 全量通过 [Depends: 2.2, 3.5, 4.3, 4.4, 5.2]
- [x] 7.3 `golangci-lint run` 通过
- [x] 7.4 用 `configs/config.example.yaml` 启动二进制，对 `POST /v1/rerank` 做 happy-path curl 验证（可使用 mock 上游或真实 Jina API key）[Depends: 5.1, 5.3]
- [x] 7.5 `openspec verify add-rerank-ingress-jina` 通过 [Depends: 7.2]
