# Phase 1 实施计划

> 面向当前仓库的第一阶段目标：先落地一个 **Azure OpenAI + OpenAI Chat Completions 兼容入口** 的可运行网关 MVP。

## 目标

构建一个基于 Go 的 LLM Gateway 第一阶段版本，具备以下能力：

- 暴露 OpenAI 兼容的 `POST /v1/chat/completions`
- 应用侧使用网关自有 `Bearer` key 鉴权
- 根据逻辑模型名路由到多个 Azure OpenAI deployment
- 支持 `X-Session-ID` 粘性会话
- 支持 `429` 冷却与自动切换节点重试
- 支持 SSE 流式透传
- 暴露基础日志、Prometheus 指标和健康检查接口

## 本阶段不做的事

- 不做 `Responses API`
- 不做 Azure 兼容风格 ingress
- 不做 Anthropic adapter
- 不做数据库
- 不做配额/预算/计费系统
- 不做管理后台
- 不做 `gin`

## 契约来源与冻结边界

## Phase 1 对外契约

Phase 1 对外只承诺一个入口：

- `POST /v1/chat/completions`

这个入口的契约来源必须锁定到：

- OpenAI 官方公开的 Chat Completions HTTP API reference

实现要求：

- 以公开 HTTP 契约为准
- 不以某个语言 SDK 的内部对象结构为准
- 不以第三方网关项目的行为为准

## Phase 1 对上游 Azure 契约

Phase 1 上游只承诺一个执行路径：

- Azure OpenAI unified `.../openai/v1/`

这个执行路径的契约来源必须锁定到：

- Microsoft 官方统一 v1 文档
- Microsoft 官方 Azure v1 lifecycle / switching endpoints / Responses 文档

当前冻结规则：

- adapter 按统一 `/openai/v1/` 路径构造请求
- `model` 传 Azure deployment name
- **`api-version` 在统一 v1 路径下默认不是必填项**

如后续需要兼容旧式 Azure path 或特殊环境：

- `api_version` 只能作为可选扩展字段补入
- 不能回头把它定义成当前 Phase 1 的默认必填字段

## 契约判断优先级

当资料冲突时，必须按以下优先级判断：

1. 官方 API reference / lifecycle 文档
2. 官方 how-to / migration 文档
3. 官方 SDK 示例
4. 官方 SDK 源码
5. 第三方项目和社区文章

## 透传实现原则

Phase 1 是“透明代理 + 少量关键字段可见”，不是“完全不关心协议”。

因此实现时必须：

- 解析路由必需字段：`model`、`stream`
- 在需要时提取 session fallback 所需内容
- 在流式或非流式响应中提取 usage / cached token 相关信息
- 其余未知字段尽量透明透传

这意味着：

- 不应在 ingress 层写严格字段白名单
- 不应因为 SDK 当前没有某字段就禁止透传
- 不应围绕单个语言 SDK 的 helper 形式设计网关接口

## 实施原则

### 1. 标准库优先

- HTTP 入口使用 `net/http` + `ServeMux`
- 日志使用 `log/slog`
- 并发控制使用标准库 `sync` / `sync/atomic`

### 2. 核心和入口解耦

- `ingress` 包负责 HTTP 协议处理
- `auth` / `catalog` / `routing` / `provider` 包不依赖具体 Web 框架

### 3. 先做最小稳定路径

只打通：

- OpenAI 兼容入口
- Azure OpenAI provider
- Chat Completions

但核心数据结构提前保留：

- `endpoint_families`
- `Provider / ModelAlias / Deployment`

这样后续加 `responses` 不必推翻模型。

## 推荐技术栈

### 运行时

- Go `1.26.2`
- `net/http`
- `context`
- `sync`
- `sync/atomic`
- `log/slog`

### 配置

- `gopkg.in/yaml.v3`

### 本地环境变量

- Phase 1 默认 **不强依赖** `github.com/joho/godotenv`
- 运行时以真实进程环境变量为准
- 配置文件中的 `${VAR_NAME}` 由项目自己的配置加载逻辑展开

建议做法：

- 提供 `configs/config.example.yaml`
- 提供 `.env.example`
- 本地开发时通过 shell / `direnv` / 手工 `export` 注入环境变量

保留项：

- 如果后面你希望“本地开箱即用”，可以把 `godotenv` 作为 **仅本地开发便利层** 加入 `cmd/gateway/main.go`
- 但不要让核心配置解析依赖 `godotenv`

### 可观测性

- `github.com/prometheus/client_golang/prometheus`
- `github.com/prometheus/client_golang/prometheus/promhttp`

### 测试

- 标准库 `testing`
- 标准库 `net/http/httptest`
- `github.com/google/go-cmp/cmp`

### 开发质量

- `go test ./...`
- `go vet ./...`
- `golangci-lint run`

### CLI

- Phase 1 默认 **不引入** `github.com/spf13/cobra`
- 启动参数先使用标准库 `flag`

原因：

- 当前只有一个主进程入口，参数非常少
- `cobra` 的优势在多子命令 CLI，例如 `serve` / `validate-config` / `migrate` / `debug`
- 现在引入 `cobra` 会比收益多一层样板

如果后续出现下面这些需求，再评估引入：

- `gateway serve`
- `gateway validate-config`
- `gateway print-effective-config`
- `gateway doctor`

### Go 版本管理

- 本机当前已安装并正在使用：`go1.24.5`
- 本机已安装 `gvm`
- `gvm listall` 显示可安装：`go1.26.2`

结论：

- **在真正开始写代码前，建议先安装并切换到 `go1.26.2`**
- 现在只是规划阶段，不必须立刻安装
- 一旦进入实现阶段，应先完成 Go 版本切换，避免本地与计划版本漂移

推荐命令：

```bash
source "$HOME/.gvm/scripts/gvm"
gvm install go1.26.2 -B
gvm use go1.26.2 --default
go version
```

说明：

- `-B` 表示优先使用 binary install
- 如果 binary 安装失败，再退回普通安装流程

替代方案：

- 也可以依赖 Go 1.21+ 的 toolchain 机制
- 但既然你本机已经在用 `gvm`，这个项目继续沿用 `gvm` 最直接

## 目录结构

```text
llm-gateway/
├── cmd/
│   └── gateway/
│       └── main.go
├── internal/
│   ├── app/
│   │   └── bootstrap.go
│   ├── config/
│   │   ├── config.go
│   │   └── types.go
│   ├── ingress/
│   │   └── oai/
│   │       ├── router.go
│   │       ├── chat_handler.go
│   │       └── parse.go
│   ├── auth/
│   │   ├── types.go
│   │   └── validator.go
│   ├── catalog/
│   │   ├── model.go
│   │   ├── deployment.go
│   │   └── registry.go
│   ├── session/
│   │   └── store.go
│   ├── routing/
│   │   ├── selector.go
│   │   ├── cooldown.go
│   │   ├── retry.go
│   │   └── types.go
│   ├── provider/
│   │   ├── types.go
│   │   └── azureopenai/
│   │       ├── adapter.go
│   │       ├── request.go
│   │       └── stream.go
│   ├── observe/
│   │   ├── logger.go
│   │   ├── metrics.go
│   │   └── middleware.go
│   └── shared/
│       ├── errs/
│       │   └── errors.go
│       ├── httpx/
│       │   ├── json.go
│       │   └── header.go
│       └── jsonx/
│           └── extract.go
├── configs/
│   └── config.example.yaml
├── go.mod
└── README.md
```

## Phase 1 配置模型

## 示例配置

```yaml
server:
  listen: ":8080"
  read_timeout: 30s
  write_timeout: 300s
  idle_timeout: 60s
  shutdown_timeout: 10s

auth:
  keys:
    - id: app-a
      value: "${GW_KEY_APP_A}"
      allow_models: ["gpt-4o"]

models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions"]
    allowed_deployments: ["azure-eastus-gpt4o", "azure-westus-gpt4o"]
    routing:
      strategy: weighted_round_robin
      sticky_header: "X-Session-ID"
      fallback_to_body_hash: true
      session_ttl: 30m

deployments:
  - id: azure-eastus-gpt4o
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "${AZURE_OPENAI_KEY_EASTUS}"
    weight: 3
    capabilities: ["chat_completions", "streaming"]
    cooldown: 60s
    max_fails: 5
    timeout: 120s

  - id: azure-westus-gpt4o
    provider: azure_openai
    base_url: "https://westus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    api_key: "${AZURE_OPENAI_KEY_WESTUS}"
    weight: 2
    capabilities: ["chat_completions", "streaming"]
    cooldown: 60s
    max_fails: 5
    timeout: 120s

observability:
  log_level: info
  metrics_enabled: true
  metrics_path: /metrics
  request_id_header: X-Request-ID

body:
  max_size: 10MB

retry:
  max_attempts: 3
  retry_statuses: [429, 500, 502, 503, 504]
```

## 配置字段设计说明

### `auth.keys`

- `id`: 日志和指标里的调用方标识
- `value`: 网关接收的 Bearer key
- `allow_models`: 当前 key 可访问的逻辑模型名

### `models`

- `alias`: 应用请求里的 `model`
- `endpoint_families`: 当前逻辑模型支持哪些入口族
- `allowed_deployments`: 当前 alias 可以路由到哪些 deployment
- `routing.sticky_header`: 当前 alias 采用哪个 Header 做会话粘性
- `routing.session_ttl`: session 绑定过期时长，后台需定时清理过期项

### `deployments`

- `provider`: 当前阶段只支持 `azure_openai`
- `base_url`: Azure OpenAI v1 统一入口
- `upstream_model`: 实际上传给 Azure 的 deployment 名
- `capabilities`: 当前 deployment 支持哪些能力
- `api_version`: **Phase 1 统一 v1 路径下默认不需要**；如果未来要兼容旧式 Azure path，再作为可选扩展字段增加
- `weight`: 必须为正整数；`weight <= 0` 视为配置错误，启动时直接失败

### `observability`

- `request_id_header`: 入站请求优先复用的 request id header，默认 `X-Request-ID`

## 核心数据结构

## 公共枚举

```go
package catalog

type EndpointFamily string

const (
    EndpointChatCompletions EndpointFamily = "chat_completions"
    EndpointResponses       EndpointFamily = "responses"
    EndpointMessages        EndpointFamily = "messages"
)

type ProviderKind string

const (
    ProviderAzureOpenAI ProviderKind = "azure_openai"
    ProviderAnthropic   ProviderKind = "anthropic"
)
```

## ModelAlias

```go
package catalog

import "time"

type RoutingPolicy struct {
    Strategy           string
    StickyHeader       string
    FallbackToBodyHash bool
    SessionTTL         time.Duration
}

type Model struct {
    Alias              string
    EndpointFamilies   []EndpointFamily
    AllowedDeployments []string
    Routing            RoutingPolicy
}
```

## Deployment

```go
package catalog

import "time"

type Deployment struct {
    ID           string
    Provider     ProviderKind
    BaseURL      string
    UpstreamModel string
    APIKey       string
    Weight       int
    Capabilities []string
    Cooldown     time.Duration
    MaxFails     int
    Timeout      time.Duration
}
```

## Auth Caller

```go
package auth

type Caller struct {
    KeyID       string
    AllowedModels map[string]struct{}
}
```

## Session 绑定

```go
package session

import "time"

type Entry struct {
    SessionID string
    ModelAlias string
    DeploymentID string
    LastSeen time.Time
    ExpiresAt time.Time
}
```

## 路由请求与结果

```go
package routing

import "llm-gateway/internal/catalog"

type SelectRequest struct {
    ModelAlias    string
    Family        catalog.EndpointFamily
    SessionID     string
    StickyEnabled bool
}

type SelectedTarget struct {
    Model      catalog.Model
    Deployment catalog.Deployment
    Attempt    int
}
```

## 核心接口

## 鉴权接口

```go
package auth

import "context"

type Validator interface {
    Validate(ctx context.Context, authorization string) (*Caller, error)
}
```

## Registry 接口

```go
package catalog

type Registry interface {
    GetModel(alias string) (*Model, error)
    GetDeployments(ids []string) ([]Deployment, error)
}
```

## 路由接口

```go
package routing

import "context"

type Selector interface {
    Select(ctx context.Context, req SelectRequest) (*SelectedTarget, error)
    ReportSuccess(ctx context.Context, target SelectedTarget)
    ReportFailure(ctx context.Context, target SelectedTarget, statusCode int, err error)
}
```

## Provider 接口

```go
package provider

import (
    "context"
    "net/http"

    "llm-gateway/internal/catalog"
)

type Invocation struct {
    Family     catalog.EndpointFamily
    Method     string
    Path       string
    Query      string
    Header     http.Header
    Body       []byte
    Stream     bool
    ModelAlias string
}

type Adapter interface {
    Kind() catalog.ProviderKind
    Supports(family catalog.EndpointFamily) bool
    Execute(ctx context.Context, dep catalog.Deployment, inv Invocation) (*http.Response, error)
}
```

## 关键请求时序

```mermaid
sequenceDiagram
    participant Client as Client App
    participant Ingress as OAI Ingress
    participant Auth as Auth Validator
    participant Parse as Request Parser
    participant Registry as Model Registry
    participant Router as Target Selector
    participant Azure as Azure Adapter
    participant AOAI as Azure OpenAI

    Client->>Ingress: POST /v1/chat/completions
    Ingress->>Auth: Validate Authorization
    Auth-->>Ingress: Caller
    Ingress->>Parse: Buffer body and parse model/stream
    Parse-->>Ingress: ParsedRequest
    Ingress->>Registry: Get model alias and candidates
    Registry-->>Ingress: Model + Deployments
    Ingress->>Router: Select target
    Router-->>Ingress: Selected deployment
    Ingress->>Azure: Execute invocation
    Azure->>AOAI: Upstream request
    AOAI-->>Azure: Response / 429 / 5xx
    Azure-->>Ingress: HTTP response
    alt success
        Ingress->>Router: ReportSuccess
        Ingress-->>Client: passthrough body / SSE stream
    else retriable failure
        Ingress->>Router: ReportFailure
        Ingress->>Router: Re-select target
        Ingress->>Azure: Retry
    end
```

## HTTP 路由设计

Phase 1 只需要下面几个端点：

- `POST /v1/chat/completions`
- `GET /healthz`
- `GET /metrics`

推荐注册方式：

```go
mux := http.NewServeMux()
mux.HandleFunc("POST /v1/chat/completions", chatHandler.Handle)
mux.HandleFunc("GET /healthz", healthHandler.Handle)
mux.Handle("GET /metrics", promhttp.Handler())
```

## 关键实现策略

## 1. 请求体解析与复用

所有 chat 请求必须先缓存 body：

- 用于解析 `model`
- 用于读取 `stream`
- 用于提取 fallback session hash
- 用于重试复用

限制：

- 默认上限 `10MB`

## 2. Session ID 提取策略

优先级：

1. `X-Session-ID`
2. 当 `fallback_to_body_hash=true` 时，从首条 user message 生成 hash
3. 都没有则不做粘性

## 3. 429 冷却策略

当某 deployment 返回 `429`：

- 立即标记为 Cooling
- 记录 `cool_until`
- 当前请求切换到其他候选 deployment
- 冷却结束后才重新参与选择

## 4. 流式透传策略

不要用“按业务 chunk 重组”的方式做 SSE。

Phase 1 原则：

- 透传上游状态码
- 透传上游 Header
- 边读边写
- 每次写出后立即 `Flush`

只在必要时做极少量包裹处理：

- 增加 `X-Accel-Buffering: no`

同时必须补一层“最终 chunk 窥探”策略：

- 在逐行透传过程中检测最后一个带 usage 的数据 chunk
- 提取 `prompt_tokens`、`completion_tokens`、`cached_tokens`
- 提取过程不能阻塞或改写透传行为
- 如果最终 chunk 缺失 usage，则日志和指标允许为空，但不能影响正常响应

## 5. 错误归一化策略

网关内部错误分类：

- `unauthorized`
- `model_not_allowed`
- `model_not_found`
- `no_available_deployment`
- `upstream_rate_limited`
- `upstream_server_error`
- `upstream_transport_error`

对应用返回时：

- 尽量保持 OpenAI 风格错误结构
- `no_available_deployment` 必须映射为 `503 Service Unavailable`
- body size 超限必须映射为 `413 Request Entity Too Large`
- 不支持的 `Content-Type` 必须映射为 `415 Unsupported Media Type`

## 6. 指标设计

Phase 1 必须有：

- `gateway_requests_total{model,caller,status}`
- `gateway_request_duration_seconds{model,caller}`
- `gateway_deployment_state{deployment}`
- `gateway_retry_total{deployment,reason}`
- `gateway_tokens_prompt_total{model,deployment}`
- `gateway_tokens_completion_total{model,deployment}`
- `gateway_sessions_active`

## 7. 日志字段

每个请求至少记录：

- `trace_id`
- `caller_id`
- `model_alias`
- `deployment_id`
- `stream`
- `attempt`
- `status_code`
- `latency_ms`
- `prompt_tokens`
- `completion_tokens`
- `cached_tokens`

## 8. Request ID / Trace ID 策略

Phase 1 明确采用：

- 优先复用入站 `X-Request-ID`
- 若缺失，则由网关生成新的 request id
- 日志中的 `trace_id` 与对外响应中的 `X-Request-ID` 使用同一值
- 该值必须回写到响应 Header，便于客户端与日志关联

## 9. 中间件顺序

Phase 1 中间件链顺序固定为：

1. request id / observe middleware
2. recover / panic to error middleware
3. auth middleware
4. business handler

说明：

- observe 放在最前面，确保未认证请求也有基础指标和 request id
- auth 在 business handler 前面执行

## 10. 非流式响应策略

普通 JSON 响应路径必须明确支持：

- 透传状态码
- 透传 header
- 直接复制 body
- 在复制 body 前或复制过程中提取 usage 字段用于日志和指标

## 11. Azure URL 拼接规则

Phase 1 必须统一约定：

- `base_url` 配置推荐以 `/openai/v1/` 结尾
- adapter 内部必须对尾部 `/` 做归一化，避免重复或缺失斜杠
- Chat Completions 实际请求路径固定为 `chat/completions`
- 最终上游 URL 由 `normalized(base_url) + "chat/completions"` 构造

## 12. Content-Type 校验

Phase 1 对 `POST /v1/chat/completions` 的入站请求要求：

- `Content-Type` 为空时，按历史兼容策略允许继续处理
- `Content-Type` 存在且不是 `application/json` 时，返回 `415`

## 13. Graceful Shutdown

Phase 1 必须支持优雅关闭：

- 使用 `signal.NotifyContext`
- 收到 `SIGINT` / `SIGTERM` 后调用 `srv.Shutdown(ctx)`
- `ctx` 超时时间来自 `server.shutdown_timeout`
- 不要求等待无限长，但必须给活跃连接一个有限完成窗口

## 实施任务拆解

## Task 1：初始化工程骨架

**目标**

建立 Go module、基础目录、启动入口和最小启动流程。

**文件**

- 创建：`go.mod`
- 创建：`cmd/gateway/main.go`
- 创建：`internal/app/bootstrap.go`
- 创建：`README.md`
- 创建：`Makefile`

**完成标准**

- `go run ./cmd/gateway` 可以启动一个空的 HTTP 服务
- `GET /healthz` 返回 `200`
- 使用标准库 `flag` 解析最小启动参数，例如 `--config`
- 使用 `signal.NotifyContext` + `srv.Shutdown(ctx)` 支持最小 graceful shutdown
- `Makefile` 至少提供 `run`、`test`、`lint`、`vet` 目标

**验证**

```bash
go run ./cmd/gateway
curl -i http://localhost:8080/healthz
```

## Task 2：实现配置加载与校验

**目标**

实现 YAML 配置读取、环境变量展开和启动时校验。

**文件**

- 创建：`internal/config/types.go`
- 创建：`internal/config/config.go`
- 创建：`configs/config.example.yaml`

**完成标准**

- 能加载完整配置
- 缺失必填项时启动失败并打印清晰错误
- `${VAR_NAME}` 能从真实环境变量中展开
- Phase 1 不要求 `.env` 自动装载
- `weight <= 0` 时启动失败
- `base_url` 非法或空时启动失败

**验证**

```bash
go test ./internal/config/...
go run ./cmd/gateway --config ./configs/config.example.yaml
```

## Task 3：实现模型与 deployment registry

**目标**

将配置中的 `models` 和 `deployments` 编译成运行时 registry。

**文件**

- 创建：`internal/catalog/model.go`
- 创建：`internal/catalog/deployment.go`
- 创建：`internal/catalog/registry.go`

**完成标准**

- 可以按 alias 获取 model
- 可以按 alias + family 获取可用 deployment 列表

**验证**

```bash
go test ./internal/catalog/...
```

## Task 4：实现网关 key 鉴权

**目标**

基于 `Authorization: Bearer <gateway-key>` 做调用方识别与模型授权。

**文件**

- 创建：`internal/auth/types.go`
- 创建：`internal/auth/validator.go`

**完成标准**

- 缺失 header 返回 401
- 非法 key 返回 401
- key 无模型权限返回 403

**验证**

```bash
go test ./internal/auth/...
```

## Task 5：实现 Session Store 和目标选择器

**目标**

实现：

- 会话粘性
- 加权轮询
- 冷却过滤
- 基础失败计数
- 过期 session 清理

**文件**

- 创建：`internal/session/store.go`
- 创建：`internal/routing/types.go`
- 创建：`internal/routing/selector.go`
- 创建：`internal/routing/cooldown.go`
- 创建：`internal/routing/retry.go`

**完成标准**

- 同一 `session_id + model_alias` 优先命中同一 deployment
- `429` 后当前 deployment 进入 Cooling
- session store 有后台定时清理过期项的机制
- 若上游提供 `Retry-After`，cooldown 取 `max(config.cooldown, retry-after)`
- 无可用 deployment 时返回 `no_available_deployment`

**验证**

```bash
go test ./internal/session/...
go test ./internal/routing/...
```

## Task 6：实现 OAI Chat Completions ingress

**目标**

实现：

- `POST /v1/chat/completions`
- body 缓存
- model / stream 解析
- session id 提取
- body size 限制
- Content-Type 校验

**文件**

- 创建：`internal/ingress/oai/router.go`
- 创建：`internal/ingress/oai/chat_handler.go`
- 创建：`internal/ingress/oai/parse.go`

**完成标准**

- 能解析请求并调用后续服务
- 返回 OAI 风格错误结构
- 使用 `io.LimitReader` 限制 body 大小
- body 超限时返回 `413`
- `Content-Type` 非 JSON 时返回 `415`
- `no_available_deployment` 映射为 `503`

**验证**

```bash
go test ./internal/ingress/oai/...
```

## Task 7：实现 Azure OpenAI adapter

**目标**

构造 Azure 上游请求并完成普通/流式转发。

**文件**

- 创建：`internal/provider/types.go`
- 创建：`internal/provider/azureopenai/adapter.go`
- 创建：`internal/provider/azureopenai/request.go`
- 创建：`internal/provider/azureopenai/stream.go`

**完成标准**

- 能将逻辑模型 alias 替换为 `upstream_model`
- 能按统一规则拼接 Azure 上游 URL
- 能透传状态码、header、body
- 能正确处理普通 JSON 响应路径
- 能在 `stream=true` 时正确 flush
- 能在流式透传中窥探最终 chunk 的 usage 信息
- `429` 时能读取 `Retry-After` 用于 cooldown 计算

**验证**

```bash
go test ./internal/provider/...
```

## Task 8：接入日志、指标与中间件

**目标**

为所有请求接入 trace_id、结构化日志和 Prometheus 指标。

**文件**

- 创建：`internal/observe/logger.go`
- 创建：`internal/observe/metrics.go`
- 创建：`internal/observe/middleware.go`

**完成标准**

- `/metrics` 可抓取
- 请求日志包含 caller、model、deployment、attempt、latency
- 中间件链顺序固定为 `observe -> recover -> auth -> handler`
- 优先复用 `X-Request-ID`，缺失则自动生成
- 响应 Header 回写 `X-Request-ID`

**验证**

```bash
go test ./internal/observe/...
curl http://localhost:8080/metrics
```

## Task 9：补端到端集成测试与 README

**目标**

使用 `httptest` + mock upstream 覆盖核心路径。

**重点覆盖**

- 普通 chat completion
- SSE streaming
- `429` 触发切 deployment
- sticky session 生效
- key 鉴权与模型授权失败
- body 超限返回 `413`
- 非 JSON `Content-Type` 返回 `415`
- request id 生成与回写
- graceful shutdown 基础行为

**文件**

- 创建：`internal/app/bootstrap_test.go`
- 创建：`internal/ingress/oai/chat_handler_test.go`
- 创建：`README.md`

**完成标准**

- `go test ./...` 通过
- README 可指导本地启动与 curl 验证

## 开发完成后的验收命令

```bash
go test ./...
go vet ./...
golangci-lint run
```

## 人工验收清单

- 应用能以 OpenAI SDK 的方式指向网关
- `Authorization: Bearer <gateway-key>` 生效
- `model: gpt-4o` 能路由到两个 Azure deployment
- `X-Session-ID` 可稳定复用 deployment
- 一个 deployment 返回 `429` 时，当前请求能切换到另一个 deployment
- `stream=true` 时响应实时透传
- `/metrics` 有可用指标

## 下一阶段衔接点

当 Phase 1 完成后，再进入：

- Phase 2：Azure 兼容 ingress + `/v1/models`
- Phase 3：`/v1/responses`
- Phase 4：Anthropic provider + native messages ingress
