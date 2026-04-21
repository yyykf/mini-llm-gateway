# Gateway 架构规划

## 规划目标

规划一个具备以下特征的 LLM Gateway：

- 对应用表现为尽量透明的统一接入层
- 第一阶段优先支持 Azure OpenAI
- 应用侧调用体验尽量接近直连 LLM
- 架构上可以平滑扩展到 Responses API 和 Anthropic 等更多供应商

## 本轮已确认的输入

### 产品约束

1. 网关需要兼容两种风格：
   - OpenAI 风格 `/v1/...`
   - Azure 兼容风格
2. 网关必须做应用侧鉴权，使用你们自己定义的 key，但应用体验要尽量接近直连。
3. Azure OpenAI 不能建模成“一个 provider 就是一个 model”。架构上要允许一个 provider 暴露多个逻辑模型和多个具体 deployment。
4. 统计先从轻量做起：
   - 打印 token
   - MVP 不落库
   - 有条件的话统计 Prompt Cache 比例

### 本轮外部证据

- Microsoft 官方文档已经明确推 Azure OpenAI 的统一 `.../openai/v1/` 入口，并说明它减少了为 Azure 单独写一套 SDK 调用路径的必要性。
- Microsoft 官方文档说明 Azure Responses API 也走统一 v1 路径，而且不仅是 `POST /v1/responses`，还包括 retrieve、delete 和 `previous_response_id` 这类状态化能力。
- Anthropic 官方文档明确提供 OpenAI SDK compatibility，但也明确说明它主要用于测试与能力对比，不是大多数生产场景的最佳长期方案。
- LiteLLM 的模式说明：用户看到的是稳定的模型名，底下可以挂多个真实 deployment，同时由网关自己管理 key。
- Portkey 的模式说明：API 格式和上游 provider 是两个维度，Chat Completions、Responses、Messages 可以和不同 provider 组合。
- openziti/llm-gateway 证明 Go 项目里完全可以同时实现 OpenAI 兼容入口、多 provider 路由、网关 key 和多节点负载均衡。

## 先回答你的三个关键问题

## 1. 文档语言

从现在开始，这个项目下我生成的规划/探索/执行文档统一使用中文。

## 2. Anthropic 后续应该保留原生端点，还是统一转成 OAI 兼容入口

结论先说：

**不要强制只保留一种入口。**

正确做法是：

- 把 **OpenAI 风格入口** 作为主入口能力
- 同时把 **Anthropic 原生 Messages 入口** 预留为另一类 endpoint family

也就是说，后续应该支持两种接入模式并存：

### 模式 A：OAI 兼容入口 -> Anthropic Adapter

适用场景：

- 应用已经统一用 OpenAI SDK
- 业务只需要通用聊天/流式/基础 tool use 能力
- 重点是少改业务代码、统一接入体验

优点：

- 应用切换成本低
- 统一网关入口体验好
- 很适合现阶段“先接 Azure，后补 Anthropic”的演进路径

缺点：

- 只能覆盖 OpenAI / Anthropic 能力交集
- 一旦要用 Anthropic 特有特性，例如 prompt caching、extended thinking、citations 等，就会出现映射损耗

### 模式 B：Anthropic 原生入口 -> Anthropic 原生 Adapter

适用场景：

- 应用明确需要 Claude 的原生能力
- 需要完整保留 Anthropic 的语义和字段

优点：

- 不丢特性
- 适配语义更自然

缺点：

- 应用不再是完全统一的 OAI SDK 体验
- 网关入口会存在多种 endpoint family

### 推荐方案

推荐采用 **双入口族并存**：

- 主产品入口：OpenAI 风格
- 原生能力入口：Anthropic Messages

不要把所有 Anthropic 能力都硬塞进 OAI 兼容入口，因为 Anthropic 官方自己也明确写了，兼容层并不适合覆盖全部长期生产能力。

这也是为什么网关核心应该按 **endpoint family** 设计，而不是只按 provider 设计。

建议从一开始把 endpoint family 抽成：

- `chat_completions`
- `responses`
- `messages`（后续给 Anthropic）

这样将来不会因为新增 Anthropic 而推翻现有架构。

## 3. Go 版本、技术栈、整体架构怎么定

### Go 版本建议

建议：

- `go.mod` 使用：`go 1.26`
- CI / 本地开发精确锁定：`Go 1.26.2`

原因：

- 这是 **2026-04-07 发布** 的官方稳定小版本
- 现在仓库还是新项目，没有历史包袱，直接上当前稳定版最合适
- Go 官方维护策略是“支持最近两个大版本”，新项目没必要从旧版本起步

如果你们部署环境后面非常保守，再考虑降到 `1.25.x`，但从当前信息看不需要。

### 技术栈建议

原则：**标准库优先，第三方只引入真正必要的库。**

#### 核心运行时

- Go `1.26.2`
- 标准库 `net/http`
- 标准库 `context`
- 标准库 `sync` / `sync/atomic`
- 标准库 `httputil` / `io` / `bufio`
- 标准库 `log/slog`

#### 配置

- `gopkg.in/yaml.v3`
- 环境变量覆盖使用轻量自实现或很薄的一层封装

原因：

- 配置模型简单，没必要一开始引入很重的配置框架

#### 可观测性

- 日志：标准库 `log/slog`
- Metrics：`github.com/prometheus/client_golang/prometheus`
- Tracing：MVP 先预留接口；需要时再接 `go.opentelemetry.io/otel`

#### 测试

- 标准库 `testing`
- `net/http/httptest`
- 差异断言推荐 `github.com/google/go-cmp/cmp`

#### 开发与质量

- `go test ./...`
- `go vet ./...`
- `golangci-lint` 作为 CI 检查

### Web 框架选择

当前结论：

- **Phase 1 不引入 `gin`**
- HTTP 入口先基于标准库 `net/http` + `ServeMux`

原因：

- 这个项目当前是网关/代理型服务，核心复杂度在鉴权、路由、重试、SSE 透传、provider adapter，而不在 CRUD 控制器样板。
- Go 标准库已经足够覆盖当前 MVP 的路由与中间件需求。
- 先不引入 `gin`，可以避免 `gin.Context` 渗透到核心包里，保持 `auth`、`routing`、`provider` 层与具体 Web 框架解耦。
- 如果后续真的出现大量后台管理接口、复杂中间件复用或团队维护偏好，再单独评估是否在 ingress 层引入 `gin`。

约束：

- 即使未来引入 `gin`，也只允许它停留在 ingress 层，不能进入核心领域包。

### 技术选型上不建议的事

- 不建议一开始就上很重的 Web 框架
- 不建议一开始就上 DDD / Clean Architecture 模板工程
- 不建议为了“未来多 provider”先造一个过大的万能 IR

这个项目更适合：

**标准 Go 项目布局 + 轻量 Ports & Adapters + package-oriented design**

## 是否有适合的 Skill

我查了一下当前技能生态。

### 本地现有 skill

没有一个非常成熟、专门针对“Go HTTP 网关架构”的本地 skill。

### 外部 skill 搜索结果

通过 `find-skills` 查到：

- `affaan-m/everything-claude-code@hexagonal-architecture`，约 `1K installs`
- `tomlord1122/tomtom-skill@golang-architect`，约 `273 installs`

判断：

- `hexagonal-architecture` 这个可以作为思想参考
- `golang-architect` 安装量太低，不建议作为主依赖

所以这次我不建议为了架构规划额外装 skill，直接按官方 Go 文档 + 开源网关源码模式来定更稳。

## 可复用的开源模式

### 模式 1：逻辑模型名 -> 多个真实 deployment

参考 LiteLLM。

意义：

- 应用请求稳定的逻辑模型名
- 网关内部自己挑选真实上游 deployment
- Azure 多地域 failover 变成配置问题，而不是业务代码问题

### 模式 2：网关 key 与 provider key 分离

参考 LiteLLM、One API、openziti/llm-gateway、Portkey。

意义：

- 应用只认证到网关
- provider 凭证全部留在服务端
- 后续可以扩展 per-key 权限、配额和限流

### 模式 3：API 格式与 provider 分离

参考 Portkey。

意义：

- Chat Completions / Responses / Messages 是入口契约维度
- Azure / Anthropic / OpenAI 是上游执行维度
- 这两个维度不能耦死

### 模式 4：对外兼容，对内原生

参考 Anthropic 官方兼容说明。

意义：

- 对外可以提供 OAI 兼容入口，降低应用改造成本
- 对内执行时应尽量保留 provider native 适配能力

## 架构方案比较

## 方案一：Azure-first 直通型内核

特点：

- 核心只围绕 Azure Chat Completions 设计
- 其他 provider 后续通过条件分支补进去

优点：

- 第一个版本最快
- 如果永远只做 Azure，短期成本最低

缺点：

- Responses API 会逼着重构
- Anthropic 会逼着重构
- provider 特性容易污染核心模型

结论：

不适合你这个目标。

## 方案二：OpenAI 兼容主入口 + Provider Adapter Core

特点：

- 对外暴露稳定入口族
- 入口请求先归一化
- 路由基于逻辑模型名
- 具体 provider 通过 adapter 执行

优点：

- 入口协议和上游 provider 分离
- Azure-first 实现仍然不复杂
- Responses API / Anthropic 可以渐进扩展
- 既保留统一入口，也保留 provider 原生能力

缺点：

- 一开始边界设计要更认真

结论：

**推荐方案。**

## 方案三：万能统一 IR-first

特点：

- 所有入口都先转成一个超级统一的内部模型
- 所有 provider 都从这个模型再翻译出去

优点：

- 理论上最“未来可扩展”

缺点：

- 现在过重
- 极容易为还不存在的需求过度设计
- 在空仓库阶段风险大

结论：

MVP 过度设计，不建议。

## 最终推荐方向

采用：

**OpenAI 兼容主入口 + Provider Adapter Core + 多 Endpoint Family**

也就是：

- 对应用：尽量统一
- 对 provider：保留原生适配边界
- 对核心：按 endpoint family 建模，不按 provider 耦死

## 核心设计决策

## 1. 架构按 endpoint family 划分，而不是按 provider 划分

从一开始定义三类入口族：

- `chat_completions`
- `responses`
- `messages`（后续 Anthropic）

重要含义：

- Router 不能只假设所有请求都是 `POST /v1/chat/completions`
- Responses API 不是 chat 的“别名”
- Anthropic 也不该被强行压平到只有 OAI 兼容模式

## 2. 支持两种兼容风格，但核心只收敛到一种内部契约

需要支持：

- OpenAI 风格入口
- Azure 兼容风格入口

推荐：

- 以 OpenAI 风格作为主内部契约
- Azure 风格只做 ingress adapter

这样可以兼顾用户诉求和核心整洁性。

## 3. 鉴权保持标准 Bearer 体验

应用侧继续用：

- `Authorization: Bearer <gateway-key>`

这样应用感觉仍然像在调用标准 LLM API。

网关内部做两层分离：

- 入站：gateway key
- 出站：provider credential

MVP 鉴权范围：

- 校验 key 是否有效
- 校验 key 可访问哪些逻辑模型
- 将 caller identity 写入日志和指标

后置：

- 配额
- 预算
- 更复杂的 key 级路由策略

## 4. 领域模型要分成四层

推荐显式引入：

- `Provider`
  - 协议 / 鉴权 / 适配边界
  - 例如 `azure_openai`、`anthropic`
- `EndpointFamily`
  - 入口契约族
  - 例如 `chat_completions`、`responses`、`messages`
- `ModelAlias`
  - 应用看到的稳定模型名
  - 例如 `gpt-4o`、`claude-sonnet`
- `Deployment`
  - 真实上游执行目标
  - 包括 provider、base_url、上游 deployment/model 标识、地域、能力、健康状态、权重

这就直接回答了 Azure 的建模问题：

- Azure 是一个 provider
- 一个 Azure provider 下面可以有很多 deployment
- 多个 deployment 可以共同支撑同一个 `ModelAlias`
- 将来一个 `ModelAlias` 也可以跨 provider 配 fallback

**不要把 provider 直接当 model。**

## 5. 路由要围绕逻辑模型名展开

推荐流程：

1. 入口层解析出 `EndpointFamily + 请求模型名`
2. 将请求模型名解析成 `ModelAlias`
3. 按调用方权限校验是否可访问
4. 找出所有满足条件的 candidate deployments
5. 结合 sticky / health / cooldown / retry 选出目标
6. 交给 provider adapter 执行

这样 Azure 多区域负载均衡和未来 Anthropic fallback 会落在同一个机制里。

## 6. Provider Adapter 内部要尽量走 native 语义

Adapter 职责：

- 构造上游 URL / Header
- 将逻辑模型名映射到 provider-native deployment/model
- 在必要时转换请求和响应
- 将 provider 错误归一化成网关错误
- 抽取 usage、rate-limit、cache 相关字段

对 Anthropic 的特殊建议：

- OAI 兼容入口可以支持
- 但内部不能只依赖 Anthropic 的 OpenAI compatibility
- 真正完整的 Claude 能力，要通过 Anthropic native adapter 保留

## 7. 会话粘性属于路由层，不属于鉴权层

推荐 Session 来源优先级：

1. `X-Session-ID`
2. 后续如果要加的显式 routing/cache hint
3. 在明确开启的情况下，使用请求内容衍生 hash 兜底

原则：

- 粘性是优化项
- 可用性优先于粘性
- 节点冷却或不可用时必须立即绕开

## 8. Prompt Cache 统计先做观察性方案

MVP 不建议过度设计 Prompt Cache。

先统计：

- `prompt_tokens`
- `completion_tokens`
- `total_tokens`
- `cached_tokens`（如果 provider 返回）
- `cache_hit_ratio = cached_tokens / prompt_tokens`

原则：

- 只基于 provider 返回的数据做统计
- 不在 MVP 阶段发明新的 cache 语义
- 先看真实流量和数据，再决定是否引入主动 cache hint / prompt fingerprint

## 推荐的 Go 项目结构

这里我不建议套很重的“分层模板工程”，而是采用 **官方 Go 推荐的 `cmd/ + internal/` 布局**，再在 `internal/` 下按职责拆小 package。

建议结构如下：

```text
llm-gateway/
├── cmd/
│   └── gateway/
│       └── main.go
├── internal/
│   ├── app/
│   │   └── bootstrap.go
│   ├── config/
│   │   └── config.go
│   ├── ingress/
│   │   ├── oai/
│   │   │   ├── chat_handler.go
│   │   │   └── responses_handler.go
│   │   └── azurecompat/
│   │       └── chat_handler.go
│   ├── auth/
│   │   ├── key.go
│   │   └── validator.go
│   ├── catalog/
│   │   ├── model_alias.go
│   │   ├── deployment.go
│   │   └── registry.go
│   ├── routing/
│   │   ├── selector.go
│   │   ├── session_affinity.go
│   │   ├── cooldown.go
│   │   └── retry.go
│   ├── provider/
│   │   ├── azureopenai/
│   │   │   ├── adapter.go
│   │   │   └── stream.go
│   │   └── anthropic/
│   │       ├── adapter.go
│   │       └── messages.go
│   ├── transport/
│   │   ├── httpclient.go
│   │   └── reverse_proxy.go
│   ├── observe/
│   │   ├── logger.go
│   │   ├── metrics.go
│   │   └── tracing.go
│   └── shared/
│       ├── errs/
│       ├── jsonx/
│       └── httpx/
├── configs/
│   └── config.example.yaml
├── go.mod
└── README.md
```

### 这个结构背后的原则

- `cmd/` 只负责进程入口和依赖装配
- `internal/` 放全部服务内部逻辑
- package 尽量小，职责单一
- 接口只放在真正的边界上
- 不是每一层都强行定义 interface

## 推荐的整体架构风格

### 推荐：轻量 Ports & Adapters

具体来说：

- 入口层：HTTP Ingress Adapters
- 核心层：Auth / Catalog / Routing
- 出口层：Provider Adapters
- 横切层：Observe / Config / Transport

优点：

- 对你这种“多协议入口 + 多 provider 出口”的网关很自然
- 不会像重型 Clean Architecture 一样样板太多
- 仍然保留了足够清晰的边界

### 不推荐：重型 DDD / Clean Architecture 模板

原因：

- 你的项目现在还是基础设施网关，不是复杂业务域系统
- 现在真正复杂的是协议适配和路由，不是领域建模
- 用太重的模板会让代码先被样板吞掉

## 推荐的配置模型

配置必须把“应用看到的模型”和“真实上游 deployment”分开。

示意：

```yaml
server:
  listen: ":8080"

auth:
  keys:
    - id: app-a
      value: "${GW_KEY_APP_A}"
      allow_models: ["gpt-4o", "gpt-4.1-nano"]

models:
  - alias: gpt-4o
    endpoint_families: ["chat_completions", "responses"]
    routing:
      strategy: weighted_round_robin
      sticky_by: x-session-id
    deployments:
      - ref: azure-eastus-gpt4o
        weight: 3
      - ref: azure-westus-gpt4o
        weight: 2

deployments:
  - id: azure-eastus-gpt4o
    provider: azure_openai
    base_url: "https://eastus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    capabilities: ["chat_completions", "responses", "streaming"]

  - id: azure-westus-gpt4o
    provider: azure_openai
    base_url: "https://westus.openai.azure.com/openai/v1/"
    upstream_model: "gpt-4o-prod"
    capabilities: ["chat_completions", "responses", "streaming"]
```

## 分阶段落地建议

## Phase 1

- 只做 Azure OpenAI
- `/v1/chat/completions`
- gateway bearer auth
- `ModelAlias -> 多 Deployment`
- sticky + cooldown + retry
- SSE 透传
- logs + Prometheus

## Phase 2

- Azure 兼容入口 adapter
- `/v1/models`
- per-key 模型访问控制
- cached token / cache ratio 日志

## Phase 3

- `/v1/responses`
- create / retrieve / delete / chaining
- 确保 router 和 provider adapter 已经是多 endpoint family 感知的

## Phase 4

- Anthropic provider adapter
- OAI 兼容入口 -> Anthropic
- Anthropic native `/v1/messages`
- 明确哪些能力只在 native path 下开放

## MVP 非目标

- 数据库计费系统
- 管理后台
- 过重的统一万能 IR
- 自动 prompt 改写
- 跨 provider 的全量高级能力无损统一

## 当前最重要的风险点

### 风险 1：入口协议混在一起

如果 Azure 风格和 OAI 风格没有在 ingress 层先归一化，handler 很快会变脆。

对策：

- Azure 风格只做 adapter
- 核心 router 不直接感知 Azure deployment-style path

### 风险 2：chat-only 内核过早固化

如果 Phase 1 就把所有抽象都写死在 chat 上，Responses API 上来时会返工。

对策：

- 现在就把 `EndpointFamily` 抽出来

### 风险 3：Anthropic 被 OAI 兼容层限制

如果未来 Claude 全走 OAI compatibility path，会在高级能力上持续受限。

对策：

- 对外允许统一入口
- 对内保留 native adapter
- 对真正特有能力保留 native ingress

### 风险 4：逻辑模型名与真实 deployment 名漂移

对策：

- 应用只看到稳定 alias
- 真实 deployment 名只存在于配置和 provider adapter 内部

## 最终结论

最终推荐的架构是：

- **OpenAI 兼容主入口**
- **Azure 兼容入口作为 adapter**
- **Gateway 自有 Bearer 鉴权**
- **ModelAlias -> Deployment 的路由模型**
- **Provider Native Adapter**
- **按 Endpoint Family 设计核心**

也就是：

**先把 Azure 做好，但架构绝不能做成 Azure-only。**

## 参考链接

- Microsoft Learn（Azure unified v1 endpoint）  
  https://learn.microsoft.com/en-us/azure/developer/ai/how-to/switching-endpoints
- Microsoft Learn（Azure Responses API）  
  https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/responses
- Anthropic（OpenAI SDK compatibility）  
  https://docs.anthropic.com/en/api/openai-sdk
- Go 官方（Organizing a Go module）  
  https://go.dev/doc/modules/layout
- Go 官方（Release History）  
  https://go.dev/doc/devel/release
- Go 官方（Effective Go）  
  https://go.dev/doc/effective_go.html
- LiteLLM configs  
  https://docs.litellm.ai/docs/proxy/configs
- LiteLLM load balancing  
  https://docs.litellm.ai/docs/proxy/load_balancing
- LiteLLM virtual keys  
  https://docs.litellm.ai/docs/proxy/virtual_keys
- Portkey universal API  
  https://portkey.ai/docs/product/ai-gateway/universal-api
- openziti llm-gateway  
  https://github.com/openziti/llm-gateway
- One API README  
  https://github.com/songquanpeng/one-api/blob/main/README.en.md
