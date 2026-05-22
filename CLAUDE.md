# LLM Gateway Repository Rules

## 1. 目标与当前阶段

本仓库当前处于 **Phase 1 MVP** 阶段，目标是实现一个基于 Go 的 LLM Gateway，第一阶段只聚焦以下能力：

- OpenAI 兼容的 `POST /v1/chat/completions`
- OpenAI 兼容的 `POST /v1/embeddings`（无流式、无 sticky session）
- Jina-first, Cohere-like 的 `POST /v1/rerank`（无流式、无 sticky session）
- 上游 provider：Azure OpenAI（chat / embeddings）、Jina（rerank）
- Gateway 自有 `Bearer` key 鉴权
- `ModelAlias -> Deployment` 路由
- `X-Session-ID` 粘性会话（仅 chat）
- `429` 冷却与自动切换 deployment 重试
- SSE 流式透传（仅 chat）
- 基础日志、Prometheus 指标、健康检查

当前阶段**明确不做**：

- `Responses API`
- Azure 兼容风格 ingress
- Anthropic provider / native messages ingress
- 数据库、计费、配额、预算
- 管理后台
- `gin`
- `cobra`

## 2. 沟通规则

- 与仓库 owner 沟通时默认使用中文
- 默认假设 owner **不熟悉 Go 开发**
- 回答技术问题时，优先解释“为什么这样设计”，不要只给术语
- 如果方案存在明显取舍，必须说清楚收益、成本和后续影响

## 3. Go 版本与本地环境

### Go 版本

- `go.mod` 目标版本：`go 1.26`
- 本地开发与 CI 推荐版本：`Go 1.26.2`

### 本机工具链管理

- 本机已安装 `gvm`
- 真正开始写代码前，应先切换到 `go1.26.2`

推荐命令：

```bash
source "$HOME/.gvm/scripts/gvm"
gvm use go1.26.2 --default
go version
```

## 4. 技术栈原则

### 标准库优先

Phase 1 优先使用标准库和轻量依赖：

- HTTP：`net/http` + `ServeMux`
- 日志：`log/slog`
- 并发：`sync` / `sync/atomic`
- 配置：`gopkg.in/yaml.v3`
- 指标：`prometheus/client_golang`
- 测试：`testing` + `httptest`

### 当前明确不用

- 不引入 `gin`
- 不引入 `cobra`
- 不强依赖 `godotenv`

### 什么时候才考虑加依赖

- `gin`：只有当 ingress 层真的出现大量后台管理接口或复杂中间件需求时再评估
- `cobra`：只有当 CLI 出现多子命令，例如 `serve` / `validate-config` / `doctor` 时再评估
- `godotenv`：只允许作为本地开发便利层，不能让核心配置加载逻辑依赖它

## 5. 工程结构原则

推荐结构：

```text
cmd/
internal/
configs/
.project_context/
```

### 结构约束

- `cmd/`：进程入口和依赖装配
- `internal/ingress`：HTTP 协议入口
- `internal/auth`：gateway key 鉴权
- `internal/catalog`：模型与 deployment 注册表
- `internal/routing`：选择目标 deployment、冷却、重试
- `internal/provider`：provider adapter
- `internal/observe`：日志、指标、追踪

### 拆分原则

- 优先按职责拆 package，不按“框架分层模板”机械拆分
- interface 只放在真正的边界上
- 不要为了“看起来高级”而提前抽象
- 小 package、清晰职责、可测试，优先于大而全的设计

## 6. 核心架构边界

### 入口族（Endpoint Family）

从架构上保留以下入口族概念：

- `chat_completions`
- `responses`
- `messages`

但 **Phase 1 只实现 `chat_completions`**。

### 领域模型

必须区分以下概念：

- `Provider`：上游协议/鉴权/适配边界
- `ModelAlias`：应用看到的稳定模型名
- `Deployment`：具体上游执行目标
- `EndpointFamily`：入口协议族

禁止把：

- provider 当成 model
- deployment 名直接暴露给调用方

### 当前 Provider 规则

Phase 1 只允许：

- `azure_openai`

### Anthropic 预留原则

后续如果增加 Anthropic：

- 可以支持 OpenAI 兼容入口
- 也应预留 Anthropic native `messages` 入口
- 不要把 Claude 的所有原生能力都强制压平到 OAI 兼容协议中

## 7. 配置与环境变量规则

### 配置文件

- 提供 `configs/config.example.yaml`
- 示例配置中使用 `${VAR_NAME}` 引用环境变量

### 环境变量

- 运行时以**真实进程环境变量**为准
- 项目自己的配置加载逻辑负责展开 `${VAR_NAME}`
- 不要求默认自动读取 `.env`

### 本地开发建议

- 可以提供 `.env.example`
- 可以通过 `source .env.local` 或临时环境变量方式启动
- 不提交任何真实密钥或凭证

## 8. 契约来源与优先级

实现接口时，必须明确区分三类契约：

1. **网关对外公开契约**
2. **网关对上游 provider 的真实契约**
3. **SDK 的语言级封装形式**

这三者里，真正需要盯死的是前两类，不是某个 SDK 的内部对象结构。

### 8.1 对外公开契约以什么为准

Phase 1 对外只实现：

- `POST /v1/chat/completions`

因此，网关对外契约的首要依据是：

- OpenAI 官方公开 HTTP API 文档中的 **Chat Completions** 契约

实现要求：

- 以公开 HTTP path / header / request body / response body / stream 事件格式为准
- 不以某个语言 SDK 的 helper API、builder 形式或本地类型定义为准
- 不因为第三方网关或旧示例代码而私自扩展或收缩字段语义

### 8.2 对上游 provider 契约以什么为准

Phase 1 当前上游：chat / embeddings 走 Azure OpenAI，rerank 走 Jina。

因此，上游执行契约的首要依据是：

- chat / embeddings：Microsoft 官方针对 **Azure OpenAI unified `/openai/v1/`** 的最新文档
- rerank：Jina 官方 `/v1/rerank` HTTP API 文档（首发唯一 rerank provider）

当前明确规则：

- 走统一 `.../openai/v1/` 路径
- `model` 传的是 Azure deployment name
- 统一 v1 路径下，`api-version` **默认不是必填项**

注意：

- 旧 Azure API 中很多资料要求每次请求显式带 `api-version`
- 但当前项目主路径已经选定为统一 v1 契约，不应再把旧式规则误当成 Phase 1 必需约束
- 如果后续需要兼容非统一 v1 路径，再将 `api_version` 设计为可选 override，而不是当前必填字段

### 8.3 证据优先级

当不同资料不一致时，按以下优先级判断：

1. Provider / 平台官方 API reference 与 lifecycle 文档
2. 官方 how-to / migration / supported-languages 文档
3. 官方 SDK 示例
4. 官方 SDK 源码
5. 第三方网关项目、博客、社区文章

规则：

- 第 1 层优先级最高
- 第 5 层只能做参考，不能拿来“钉死契约”

### 8.4 Phase 1 的具体执行原则

Phase 1 必须遵循：

- 对外：遵循当前 OpenAI Chat Completions 公共 HTTP 契约
- 对内：遵循 Azure 当前统一 `/openai/v1/` 契约
- 对实现：只解析路由与观测必需字段，其余字段尽量透明透传

这意味着：

- 不对请求体做过度的字段白名单校验
- 不围绕某个 SDK 的对象结构写适配代码
- 只重点读取 `model`、`stream`、session fallback 需要的内容、以及最终 usage / cached token 信息
- 对未知字段尽量保持透传

## 9. HTTP 与代理实现规则

### 请求处理

- 所有 `chat/completions` 请求必须先缓存 body
- 缓存 body 的用途：
  - 解析 `model`
  - 解析 `stream`
  - 提取 fallback session hash
  - 重试复用

### Session ID 优先级

1. `X-Session-ID`
2. 明确开启时，基于请求体生成 fallback hash
3. 都没有则不做粘性

### 重试与冷却

- `429`：deployment 立即进入 Cooling，当前请求切换其他候选 deployment
- 部分 `5xx` / timeout：允许重试
- 无可用 deployment：返回清晰错误，而不是静默降级

### Streaming

- SSE 采用透传策略
- 不要为了“统一格式”重组业务 chunk
- 写出后立即 `Flush`
- 必要时补 `X-Accel-Buffering: no`

## 10. 编码原则

- KISS、YAGNI、DRY
- 标准库优先，第三方依赖克制
- context 作为边界参数显式传递
- 错误要可归类、可追踪、可观察
- 不要引入重型框架式样板
- 不要为了未来 provider 提前造一个万能 IR

### 命名与风格

- 包名简短、稳定、语义清晰
- 导出类型和字段只在确有边界需求时开放
- 注释优先解释“为什么”，不是翻译代码

## 11. 测试与验证要求

### 最低要求

只要开始有 Go 代码，就应优先保证这些命令可运行：

```bash
go test ./...
go vet ./...
golangci-lint run
```

### 必须重点覆盖的场景

- key 鉴权成功 / 失败
- 模型授权失败
- `ModelAlias -> Deployment` 解析
- sticky session
- `429` 触发冷却与重试
- SSE 流式透传

### 声明完成前的要求

- 没跑验证，不要说“已经完成”
- 如果因为仓库还没初始化完导致没法跑，要明确说明没法跑的原因

## 12. 当前阶段的一句话原则

先把 **Azure OpenAI + OpenAI Chat Completions + Gateway 自有鉴权 + 稳定路由与流式透传** 做扎实，再考虑扩展 Responses、Anthropic 和更多外围能力。
