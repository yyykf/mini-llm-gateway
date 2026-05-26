# LLM Gateway 工程规约

项目对外文档见 [README.md](./README.md) / [README.zh-CN.md](./README.zh-CN.md)；路线图与版本里程碑也在 README 维护。

子目录详细规约（按 path 自动加载，无需手动引入）：

- `.claude/rules/contracts.md` — 契约来源与执行原则（`internal/ingress/**`、`internal/provider/**` 触发）
- `.claude/rules/ingress.md` — HTTP / 代理实现规则（`internal/ingress/**` 触发）
- `.claude/rules/provider.md` — provider 装配规则（`internal/provider/**`、`internal/app/bootstrap.go` 触发）

## 1. 项目定位

仓库：`yyykf/mini-llm-gateway`，Go 语言实现的轻量 LLM Gateway。

当前能力：

- OpenAI 兼容 `POST /v1/chat/completions`（含 SSE 流式、`X-Session-ID` sticky session）
- OpenAI 兼容 `POST /v1/embeddings`（无流式、无 session）
- Jina-first、Cohere-shape 的 `POST /v1/rerank`（无流式、无 session）
- 上游 provider：Azure OpenAI（chat / embeddings）、Jina（rerank）
- 网关自有 Bearer key 鉴权 + 按 key 的模型 ACL
- `ModelAlias → Deployment` 路由、加权轮询、`429` 冷却与跨 deployment 重试
- 基础日志（`log/slog`）、Prometheus 指标、健康检查、优雅退出

明确**不在当前实现内**的能力：`Responses API` ingress、Azure 兼容风格 ingress、Anthropic provider 与 native `messages` ingress、数据库、计费、配额、预算、管理后台。

## 2. Go 版本与本地工具链

- `go.mod` 锁定 `go 1.26`，本地与 CI 推荐 `Go 1.26.2`
- 本机用 `gvm` 管理 Go 版本：

```bash
source "$HOME/.gvm/scripts/gvm"
gvm use go1.26.2 --default
```

## 3. 技术栈原则

**标准库优先**：HTTP `net/http`+`ServeMux`、日志 `log/slog`、并发 `sync`/`sync/atomic`、配置 `gopkg.in/yaml.v3`、指标 `prometheus/client_golang`、测试 `testing`+`httptest`。

**不引入**：`gin`、`cobra`、`godotenv`（强依赖）。

**触发条件式规则**：

- `gin`：只有 ingress 出现大量后台管理接口或复杂中间件需求时再评估
- `cobra`：只有 CLI 出现多子命令（如 `serve` / `validate-config` / `doctor`）时再评估
- `godotenv`：只允许作为本地开发便利层，不能让核心配置加载逻辑依赖它

## 4. 工程结构

```text
cmd/gateway/                  # 进程入口、依赖装配
internal/
  app/                        # bootstrap：装配所有组件成一个 http.Handler
  auth/                       # Bearer key 鉴权与 caller 模型 ACL
  catalog/                    # alias / deployment / endpoint family / provider 注册表
  config/                     # yaml 加载与 ${VAR} 展开
  ingress/{oai,cohere}/       # HTTP 入口（详见 .claude/rules/ingress.md）
  observe/                    # log/slog、Prometheus、X-Request-ID 中间件
  provider/{azureopenai,jina}/ # provider adapter（详见 .claude/rules/provider.md）
  routing/                    # selector、cooldown、加权轮询、sticky 选择
  session/                    # sticky session store（仅 chat）
  shared/httpx/               # 跨 ingress 的 HTTP 工具
configs/                      # config.example.yaml 与场景示例
.project_context/             # owner ↔ Claude 协作的探索/规划/执行/审查记录
```

### 拆分原则

- 按职责拆 package，不按"框架分层模板"机械拆分
- interface 只放在真正的边界上
- 不要为了"看起来高级"而提前抽象
- 小 package、清晰职责、可测试，优先于大而全的设计

## 5. 核心领域模型

必须严格区分：

- `Provider`：上游协议 / 鉴权 / 适配边界（`azure_openai`、`jina`）
- `ModelAlias`：应用看到的稳定模型名
- `Deployment`：具体上游执行目标（例如某个区域的某个 Azure deployment）
- `EndpointFamily`：入口协议族（`chat_completions`、`embeddings`、`rerank`）

禁止：把 provider 当成 model；把 deployment 名直接暴露给调用方。

## 6. 配置与环境变量

- `configs/config.example.yaml` 是权威示例，用 `${VAR_NAME}` 引用环境变量
- 运行时以**真实进程环境变量**为准；配置加载逻辑负责展开 `${VAR_NAME}`
- 不要求默认自动读取 `.env`；本地开发可 `source .env.local` 或临时 export
- 不提交任何真实密钥或凭证

## 7. 编码原则

- KISS、YAGNI、DRY
- 标准库优先，第三方依赖克制
- context 作为边界参数显式传递
- 错误要可归类、可追踪、可观察
- 不要引入重型框架式样板
- 不要为了未来 provider 提前造一个万能 IR

### 命名与风格

- 包名简短、稳定、语义清晰
- 导出类型和字段只在确有边界需求时开放
- 注释优先解释"为什么"，不是翻译代码

### Module path 不变量

- Go module path 必须与 GitHub 仓库实际路径保持一致（当前 `github.com/yyykf/mini-llm-gateway`）
- 不要在 `go.mod` 中写"未来才可能存在"的占位组织名

## 8. 测试与验证

**本地命令**：

```bash
make test    # go test ./...
make vet     # go vet ./...
make lint    # golangci-lint run（配置见 .golangci.yml）
make run     # go run ./cmd/gateway
make build   # go build -o bin/gateway ./cmd/gateway
```

启用的 linter：默认 standard 组（errcheck / gosimple / govet / ineffassign / staticcheck / unused）+ `bodyclose` / `errorlint` / `nilerr` / `unconvert` / `misspell` / `goconst` / `gofmt` / `goimports`。本地与 CI 共用同一份配置。

**CI**（`.github/workflows/ci.yml`）在 push / PR 到 `main` 时并行执行 `lint`（golangci-lint）与 `test`（go vet + go test -race -count=1）两个 job。

### 必须覆盖的场景

**通用（三个入口都要有）**：key 鉴权成功 / 失败、模型 ACL（`allow_models` 拒绝）、`ModelAlias → Deployment` 解析与 capability 筛选、`429` 触发冷却与跨 deployment 重试。

**Chat 专属**：`X-Session-ID` sticky session + body-hash fallback、SSE 流式透传（含 usage 在 stream 结束后窥探）。

### 声明完成前的要求

- 没跑验证，不要说"已经完成"
- 因为环境原因无法跑验证时，必须显式说明无法跑的原因

## 9. 一句话原则

**稳态路由 + 真实契约透传 + 标准库优先** 是这个项目的硬骨头。任何新能力（无论新 provider、新 endpoint family，还是新观测点）先回答："会不会破坏这三件事？"
