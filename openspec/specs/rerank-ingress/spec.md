# rerank-ingress Specification

## Purpose
TBD - created by archiving change add-rerank-ingress-jina. Update Purpose after archive.
## Requirements
### Requirement: 暴露 Jina-first, Cohere-like 的 rerank 入口
网关 SHALL 在 `POST /v1/rerank` 上暴露 rerank 入口，对外形状以首发 provider Jina `/v1/rerank` 真实契约为强承诺字段（`model` 必填；`query`、`documents`、`top_n`、`return_documents` 与响应侧 `results[].index`、`results[].relevance_score`、`results[].document?`、`usage.total_tokens?` 等贴近业界事实风格）。**网关请求体仅强校验 `model` 字段**；其余字段不做白名单校验、不做必填校验，全部透传到上游，由上游做业务校验并由网关透传上游错误。响应体与上游响应一致透传。

#### Scenario: 合法请求获得上游响应
- **WHEN** 已鉴权调用方以 `Content-Type: application/json` POST 一个包含 `model` 字段的合法 JSON 体到 `/v1/rerank`，且上游 Jina 返回 200
- **THEN** 网关 MUST 返回 `200`，响应体 MUST 原样透传上游响应（包括 `results[]`、`usage` 等字段）

#### Scenario: 缺失 model 字段
- **WHEN** 请求体缺少 `model` 字段或 `model` 为空字符串
- **THEN** 网关 MUST 返回 `400` 与 `error.code = "invalid_request"`，且 NOT 调用任何上游 deployment

#### Scenario: model 字段类型非字符串
- **WHEN** 请求体 `model` 字段存在但不是字符串（如数字、对象、数组）
- **THEN** 网关 MUST 返回 `400 invalid_request`，且 NOT 调用任何上游 deployment

#### Scenario: 请求体不是合法 JSON
- **WHEN** 请求体不是合法 JSON
- **THEN** 网关 MUST 返回 `400 invalid_request`，且 NOT 调用任何上游 deployment

#### Scenario: 非 JSON Content-Type
- **WHEN** 请求 `Content-Type` 不是 `application/json`
- **THEN** 网关 MUST 返回 `415 unsupported_media_type`

#### Scenario: 请求体超过配置上限
- **WHEN** 请求体大于 `body.max_size`
- **THEN** 网关 MUST 返回 `413 body_too_large`

#### Scenario: 透传非 model 字段
- **WHEN** 请求体含 `query`、`documents`、`top_n`、`return_documents` 等网关不消费的字段
- **THEN** 网关 MUST 把请求体原样透传到上游（仅替换 `model` 字段值为 `deployment.upstream_model`），不修改其它字段

#### Scenario: 缺业务必填字段时上游错误透传
- **WHEN** 请求体含 `model` 但缺 `query` 或 `documents`，上游 Jina 据此返回 4xx 业务错误
- **THEN** 网关 MUST NOT 在 ingress 层提前拦截，MUST 把上游 4xx 状态码与响应体透传给调用方（与"不可重试 4xx 透传"行为一致）

### Requirement: 鉴权与模型授权
rerank 入口 SHALL 复用网关现有 Bearer key 鉴权，并基于 `Caller.allow_models` 做模型授权。

#### Scenario: 缺失或非法 Bearer key
- **WHEN** 请求 `Authorization` 头缺失、非 Bearer 形式、或 token 不在配置内
- **THEN** 网关 MUST 返回 `401 invalid_api_key`

#### Scenario: key 无权访问该 alias
- **WHEN** 调用方持有有效 key 但其 `allow_models` 不包含请求的 `model`
- **THEN** 网关 MUST 返回 `403 model_not_allowed`

### Requirement: Endpoint family 与 capability 校验
模型 SHALL 在配置中声明支持 `rerank` family，目标 deployment MUST 在 `capabilities` 中声明 `rerank`。

#### Scenario: alias 未注册
- **WHEN** 请求的 `model` 在配置中不存在
- **THEN** 网关 MUST 返回 `404 model_not_found`

#### Scenario: alias 不支持 rerank family
- **WHEN** 请求的 `model` 在配置中存在但 `endpoint_families` 不包含 `rerank`
- **THEN** 网关 MUST 返回 `404 model_not_found`，并 NOT 走重试

#### Scenario: alias 下没有具备 rerank 能力的 deployment
- **WHEN** 模型的 `allowed_deployments` 列表中所有 deployment 的 `capabilities` 都不包含 `rerank`
- **THEN** 网关 MUST 返回 `503 no_available_deployment`

#### Scenario: 部分 deployment 不具备能力
- **WHEN** `allowed_deployments` 中只有部分 deployment 的 `capabilities` 包含 `rerank`
- **THEN** 网关 MUST 仅在具备能力的 deployment 之间路由，忽略其余 deployment

### Requirement: Jina 上游路径与协议
对 `provider=jina` 的 deployment，网关 SHALL 按以下规则向上游发起请求：

- 路径：`{base_url}/rerank`（标准 `base_url` 为 `https://api.jina.ai/v1/`）
- 鉴权头：`Authorization: Bearer <api_key>`
- 请求体：把 `model` 字段值替换为 `deployment.upstream_model`，其余字段透传

#### Scenario: 上游 URL 拼接
- **WHEN** deployment `base_url = "https://api.jina.ai/v1/"` 且收到 rerank 请求
- **THEN** adapter MUST 向 `https://api.jina.ai/v1/rerank` 发起 POST

#### Scenario: 上游 model 替换
- **WHEN** 调用方传 `model: "jina-reranker-v2"`，命中 deployment 的 `upstream_model: "jina-reranker-v2-base-multilingual"`
- **THEN** 上游请求体 `model` 字段 MUST 是 `"jina-reranker-v2-base-multilingual"`，调用方原值不会被透传

#### Scenario: 非 rerank family 调用 Jina adapter
- **WHEN** Jina adapter 收到 `Invocation.Family` 不是 `rerank` 的调用（不应在正常装配下发生）
- **THEN** adapter MUST 返回错误，且 NOT 向 Jina 发起任何请求

#### Scenario: body 不是合法 JSON
- **WHEN** Invocation.Body 不是合法 JSON
- **THEN** adapter MUST 原样透传 body 到上游，不在网关侧报错

### Requirement: 多 provider 装配与分发
网关 SHALL 在 bootstrap 阶段维护 `map[ProviderKind]Adapter` 注册表，chat / embeddings / rerank 三个 handler 持有同一份 map；每次请求在 selector 选定 deployment 后，handler MUST 按 `deployment.provider` 查表取对应 adapter 执行。同时 chat handler MUST 与 embeddings / rerank handler 在 family / capability 校验上对齐，防止跨 family 的 deployment 错配只在运行时暴露。

#### Scenario: 启动期 provider 已实现
- **WHEN** 配置中所有 deployment 的 `provider` 字段值均在 adapter map 内
- **THEN** `bootstrap.Build` MUST 成功返回 handler

#### Scenario: 启动期 provider 未实现
- **WHEN** 配置中存在 deployment 的 `provider` 值（如 `"anthropic"`）不在 adapter map 内
- **THEN** `bootstrap.Build` MUST 返回错误，错误信息 MUST 包含具体的 `provider` 名与 `deployment.id`，且 NOT 启动服务

#### Scenario: 跨 provider 同一进程路由
- **WHEN** 同一进程内同时配置了 `provider: azure_openai`（chat / embeddings）与 `provider: jina`（rerank）的 deployment，调用方分别请求 `/v1/chat/completions`、`/v1/embeddings`、`/v1/rerank`
- **THEN** 每条请求 MUST 被正确路由到对应 provider 的 adapter，互不串扰

#### Scenario: chat alias 错配 jina deployment
- **WHEN** 配置中存在 chat alias，其 `allowed_deployments` 指向 `provider: jina` 的 deployment（该 deployment `capabilities` 不含 `chat_completions`），调用方请求 `/v1/chat/completions` 时携带该 alias
- **THEN** 网关 MUST 在 ingress 层通过 `chat_completions` capability 过滤拦掉该 deployment；过滤后无可用 deployment 时返回 `503 no_available_deployment`，MUST NOT 调用 jina adapter、MUST NOT 退化为 `502 upstream_error`

#### Scenario: chat alias 未声明 chat_completions family
- **WHEN** 配置中存在 alias，其 `endpoint_families` 不含 `chat_completions`，调用方请求 `/v1/chat/completions` 时携带该 alias
- **THEN** 网关 MUST 返回 `404 model_not_found`，且 NOT 走重试，与 embeddings / rerank handler 的 family 校验行为一致

### Requirement: 路由、冷却与重试
rerank 入口 SHALL 复用 chat / embeddings 已有的 selector、cooldown 与重试链路。

#### Scenario: 上游 429 触发冷却与切换
- **WHEN** 第一次选中的 deployment 上游返回 `429`，且配置 `retry.max_attempts >= 2`、`retry_statuses` 包含 `429`，且存在其它可用 rerank deployment
- **THEN** 网关 MUST 让该 deployment 进入冷却（`max(deployment.cooldown, Retry-After)`），并在剩余可选 deployment 中重新调度，不向调用方回 429

#### Scenario: 全部 deployment 不可用
- **WHEN** 所有具备 rerank 能力的 deployment 已被冷却或重试用尽
- **THEN** 网关 MUST 返回 `502 upstream_error` 或 `503 no_available_deployment`（与 chat / embeddings 行为一致）

#### Scenario: 网络错误也触发冷却
- **WHEN** Jina adapter 调用上游过程中出现网络错误
- **THEN** 该 deployment MUST 被 `ReportFailure` 标记冷却，并在剩余 deployment 中重试

#### Scenario: 不可重试错误直接返回
- **WHEN** 上游返回 `400`、`401`、`403`、`404`（不在 `retry.retry_statuses` 中的状态码）
- **THEN** 网关 MUST 不重试，原状态码与响应体透传给调用方

### Requirement: 流式与 sticky session 不适用
rerank 入口 SHALL NOT 支持流式响应，SHALL NOT 读取或写入 `X-Session-ID`，SHALL NOT 使用 body-hash fallback。

#### Scenario: 请求带 X-Session-ID
- **WHEN** 请求头携带 `X-Session-ID`
- **THEN** 网关 MUST 不进行任何 sticky 绑定，session store NOT 被写入

#### Scenario: model.routing 配置含 sticky 字段
- **WHEN** rerank 模型的 `routing` 字段填写了 `sticky_header` / `fallback_to_body_hash` / `session_ttl`
- **THEN** rerank handler MUST 忽略这些字段，处理流程不变

### Requirement: 可观测性
rerank 入口 SHALL 复用现有 slog 日志与 Prometheus 指标。

#### Scenario: 成功请求发出指标
- **WHEN** rerank 请求成功 `200` 完成且上游响应包含 `usage.total_tokens`
- **THEN** `RequestsTotal{model, key_id, status="200"}`、`RequestDuration{model, key_id}` MUST 被更新；`TokensPrompt{model, deployment_id}` MUST 写入上游 `total_tokens` 的值

#### Scenario: 重试触发计数
- **WHEN** 一次请求经历 `429` 重试后成功
- **THEN** `RetryTotal{deployment, reason="status_429"}` MUST 自增 1

#### Scenario: 日志含 family 字段
- **WHEN** rerank 请求完成（成功或失败）
- **THEN** 网关 MUST 输出一条 slog 记录，字段 MUST 包含 `family="rerank"`、`request_id`、`caller_id`、`model_alias`、`deployment_id`、`status_code`、`latency_ms`

