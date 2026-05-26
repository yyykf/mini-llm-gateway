# embeddings-ingress Specification

## Purpose
TBD - created by archiving change add-embeddings-ingress. Update Purpose after archive.
## Requirements
### Requirement: 暴露 OpenAI 兼容的 embeddings 入口
网关 SHALL 在 `POST /v1/embeddings` 上暴露与 OpenAI 公开 HTTP 契约一致的 embeddings 入口。请求体 MUST 至少包含 `model` 与 `input`，其余字段保持透传，不做白名单校验。响应体与上游响应一致透传。

#### Scenario: 合法请求获得上游响应
- **WHEN** 已鉴权调用方以 `Content-Type: application/json` POST 一个包含 `model` 与 `input` 的合法 JSON 体到 `/v1/embeddings`
- **THEN** 网关 MUST 返回 `200`，响应体 MUST 与上游 `data[].embedding`、`usage.prompt_tokens`、`usage.total_tokens` 字段同构透传

#### Scenario: 缺失 model 字段
- **WHEN** 请求体缺少 `model` 字段或 `model` 为空字符串
- **THEN** 网关 MUST 返回 `400` 与 `error.code = "invalid_request"`，且 NOT 调用任何上游 deployment

#### Scenario: 非 JSON Content-Type
- **WHEN** 请求 `Content-Type` 不是 `application/json`
- **THEN** 网关 MUST 返回 `415 unsupported_media_type`

#### Scenario: 请求体超过配置上限
- **WHEN** 请求体大于 `body.max_size`
- **THEN** 网关 MUST 返回 `413 body_too_large`

#### Scenario: 透传未知字段
- **WHEN** 请求体含 `dimensions`、`encoding_format`、`user` 等网关不消费的字段
- **THEN** 网关 MUST 把请求体原样透传到上游，不修改这些字段

### Requirement: 鉴权与模型授权
embeddings 入口 SHALL 复用网关现有 Bearer key 鉴权，并基于 `Caller.allow_models` 做模型授权。

#### Scenario: 缺失或非法 Bearer key
- **WHEN** 请求 `Authorization` 头缺失、非 Bearer 形式、或 token 不在配置内
- **THEN** 网关 MUST 返回 `401 invalid_api_key`

#### Scenario: key 无权访问该 alias
- **WHEN** 调用方持有有效 key 但其 `allow_models` 不包含请求的 `model`
- **THEN** 网关 MUST 返回 `403 model_not_allowed`

### Requirement: Endpoint family 校验
模型 SHALL 在配置中声明支持 `embeddings` family，目标 deployment MUST 在 `capabilities` 中声明 `embeddings`。

#### Scenario: alias 不支持 embeddings family
- **WHEN** 请求的 `model` 在配置中存在但 `endpoint_families` 不包含 `embeddings`
- **THEN** 网关 MUST 返回 `404 model_not_found`，并 NOT 走重试

#### Scenario: alias 下没有具备 embeddings 能力的 deployment
- **WHEN** 模型的 `allowed_deployments` 列表中所有 deployment 的 `capabilities` 都不包含 `embeddings`
- **THEN** 网关 MUST 返回 `503 no_available_deployment`

#### Scenario: 部分 deployment 不具备能力
- **WHEN** `allowed_deployments` 中只有部分 deployment 的 `capabilities` 包含 `embeddings`
- **THEN** 网关 MUST 仅在具备能力的 deployment 之间路由，忽略其余 deployment

### Requirement: 上游路径与协议
对 `provider=azure_openai` 的 deployment，网关 SHALL 按以下规则向上游发起请求：

- 路径：`{base_url}/embeddings`（`base_url` 与 chat 共用，统一指向 `/openai/v1/`）
- 鉴权头：`Authorization: Bearer <api_key>`
- 请求体：把 `model` 字段值替换为 `deployment.upstream_model`，其余字段透传

#### Scenario: 上游 URL 拼接
- **WHEN** deployment `base_url = "https://eastus.openai.azure.com/openai/v1/"` 且收到 embeddings 请求
- **THEN** adapter MUST 向 `https://eastus.openai.azure.com/openai/v1/embeddings` 发起 POST

#### Scenario: 上游 model 替换
- **WHEN** 调用方传 `model: "text-embedding-ada-002"`，命中 deployment 的 `upstream_model: "ada002-prod"`
- **THEN** 上游请求体 `model` 字段 MUST 是 `"ada002-prod"`，调用方原值不会被透传

#### Scenario: 不同 family 路径分发
- **WHEN** 同一个 adapter 实例先后处理 `chat_completions` 与 `embeddings` family 的 invocation
- **THEN** 上游路径 MUST 分别为 `chat/completions` 与 `embeddings`，且其它 header / 鉴权行为一致

### Requirement: 路由、冷却与重试
embeddings 入口 SHALL 复用 chat 已有的 selector、cooldown 与重试链路。

#### Scenario: 上游 429 触发冷却与切换
- **WHEN** 第一次选中的 deployment 上游返回 `429`，且配置 `retry.max_attempts >= 2`
- **THEN** 网关 MUST 让该 deployment 进入冷却（`max(deployment.cooldown, Retry-After)`），并在剩余可选 deployment 中重新调度，不向调用方回 429

#### Scenario: 全部 deployment 不可用
- **WHEN** 所有具备 embeddings 能力的 deployment 已被冷却或重试用尽
- **THEN** 网关 MUST 返回 `503 no_available_deployment` 或 `502 upstream_error`（与 chat 行为一致）

#### Scenario: 网络错误也触发冷却
- **WHEN** adapter 调用上游过程中出现网络错误
- **THEN** 该 deployment MUST 被 `ReportFailure` 标记冷却，并在剩余 deployment 中重试

#### Scenario: 不可重试错误直接返回
- **WHEN** 上游返回 `400`、`401`、`403`、`404`（不在 `retry.retry_statuses` 中的状态码）
- **THEN** 网关 MUST 不重试，原状态码与响应体透传给调用方

### Requirement: 流式与 sticky session 不适用
embeddings 入口 SHALL NOT 支持流式响应，SHALL NOT 读取或写入 `X-Session-ID`，SHALL NOT 使用 body-hash fallback。

#### Scenario: 请求体声明 stream
- **WHEN** 请求体包含 `"stream": true`
- **THEN** 网关 MUST 忽略该字段（透传到上游由上游决定，但 handler 自身不进入流式分支）；handler MUST 不向客户端写 SSE

#### Scenario: 请求带 X-Session-ID
- **WHEN** 请求头携带 `X-Session-ID`
- **THEN** 网关 MUST 不进行任何 sticky 绑定，session store NOT 被写入

### Requirement: 可观测性
embeddings 入口 SHALL 复用现有 slog 日志与 Prometheus 指标。

#### Scenario: 成功请求发出指标
- **WHEN** embeddings 请求成功 `200` 完成
- **THEN** `RequestsTotal{model, key_id, status="200"}`、`RequestDuration{model, key_id}`、`TokensPrompt{model, deployment_id}` MUST 被更新；`TokensCompletion` 在 embeddings 上恒为 0 是允许的

#### Scenario: 重试触发计数
- **WHEN** 一次请求经历 `429` 重试后成功
- **THEN** `RetryTotal{deployment, reason="status_429"}` MUST 自增 1

