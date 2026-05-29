# mini-llm-gateway

[![Release](https://img.shields.io/github/v/release/yyykf/mini-llm-gateway?sort=semver)](https://github.com/yyykf/mini-llm-gateway/releases/latest)
[![CI](https://github.com/yyykf/mini-llm-gateway/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/yyykf/mini-llm-gateway/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/yyykf/mini-llm-gateway.svg)](https://pkg.go.dev/github.com/yyykf/mini-llm-gateway)
[![Go Report Card](https://goreportcard.com/badge/github.com/yyykf/mini-llm-gateway)](https://goreportcard.com/report/github.com/yyykf/mini-llm-gateway)
[![Go](https://img.shields.io/badge/go-1.26.2-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)
[![OpenAI Compatible](https://img.shields.io/badge/API-OpenAI%20compatible-412991?logo=openai&logoColor=white)](#api-%E7%A4%BA%E4%BE%8B)

<p align="center">
  <img src="./docs/assets/mini-llm-gateway-banner.png" alt="mini-llm-gateway 架构横幅" width="100%">
</p>

一个用 Go 写的最小可用的 OpenAI 兼容 LLM 网关。Phase 1 在统一入口下代理 **Azure OpenAI**（chat / embeddings）与 **Jina**（rerank），提供 Bearer 鉴权、模型别名、粘性会话、加权路由、自动故障切换与 Prometheus 可观测性。

> 标准库优先，不引入 `gin`、不引入 `cobra`，没有意外。

简体中文 · [English](./README.md)

---

## 亮点

- **OpenAI 兼容 HTTP 接口** — `POST /v1/chat/completions`、`POST /v1/embeddings`、Jina-first 的 `POST /v1/rerank`。客户端继续用 OpenAI SDK 或裸 `curl` 即可。
- **模型别名** — 应用调用 `gpt-4o`，网关把它解析到 N 个具体的 Azure deployment 之一。上游资源名不会泄漏给调用方。
- **健壮的路由** — 加权轮询选择，遇到 `429` / `5xx` / 超时自动故障切换，每个 deployment 有独立冷却，单次请求支持跨 deployment 重试。
- **粘性会话（仅 chat）** — `X-Session-ID` 把一次对话固定到某个 deployment，持续整个 session TTL；header 缺失时可选地降级到请求体 hash。
- **SSE 透传** — 流式响应原样转发、即时 flush，并设置 `X-Accel-Buffering: no` 防止反向代理缓冲。
- **按 key 鉴权 + 模型白名单** — 每个网关 key 携带 `allow_models` 列表，访问会在调用上游前校验。
- **可观测性** — 结构化 `log/slog`、`X-Request-ID` 贯穿、Prometheus `/metrics`（请求数、延迟、token 用量、重试次数、活跃 session 数）。
- **优雅生命周期** — `SIGINT` / `SIGTERM` 触发可配置的关闭超时；后台 session 清理保证 gauge 准确。

## 阶段定位

当前是 Phase 1 MVP。以下能力**明确不在本阶段范围内**：`Responses API`、Anthropic native ingress、数据库支持的配额 / 计费 / 预算、管理后台。完整范围说明见 [`CLAUDE.md`](./CLAUDE.md)。

## 架构速览

```
┌─────────┐   Bearer key       ┌────────────────────────────────────────┐
│  客户端 │ ─────────────────▶ │  ingress (oai, cohere)                 │
└─────────┘   X-Session-ID     │   • content-type / body-size 校验      │
                               │   • OpenAI / Jina 请求解析             │
                               └─────────────┬──────────────────────────┘
                                             │
                              ┌──────────────▼──────────────┐
                              │ auth → catalog → routing    │
                              │   • key 与模型 ACL          │
                              │   • alias → deployments     │
                              │   • 加权轮询 + 冷却         │
                              │   • 粘性 session 查找       │
                              └──────────────┬──────────────┘
                                             │
                              ┌──────────────▼──────────────┐
                              │ provider 适配器             │
                              │   azureopenai · jina        │
                              └──────────────┬──────────────┘
                                             │
                       ┌─────────────────────┼─────────────────────┐
                       ▼                                           ▼
              Azure OpenAI                                       Jina
              /openai/v1/...                              /v1/rerank
```

`internal/` 内部包结构：`app`、`auth`、`catalog`、`config`、`ingress/{oai,cohere}`、`observe`、`provider/{azureopenai,jina}`、`routing`、`session`、`shared/httpx`。

## 环境要求

- **Go 1.26.2**（项目 `go.mod` 钉到 `go 1.26`，推荐 `gvm use go1.26.2`）
- 上游凭证：至少一个用于 chat / embeddings 的 Azure OpenAI deployment，以及一个用于 rerank 的 Jina API key
- 你自己定的网关 key（任意不透明字符串）用于客户端鉴权

## 快速开始

```bash
# 1. 克隆
git clone git@github.com:yyykf/mini-llm-gateway.git
cd mini-llm-gateway

# 2. 切换 Go 工具链（可选但推荐）
source "$HOME/.gvm/scripts/gvm" && gvm use go1.26.2

# 3. 复制示例配置并按需修改（或继续用环境变量占位）
cp configs/config.example.yaml configs/config.yaml

# 4. 导出配置中通过 ${...} 引用的密钥
export GW_KEY_APP_A="sk-local-dev-key"
export AZURE_OPENAI_KEY_EASTUS="..."
export AZURE_OPENAI_KEY_WESTUS="..."
export JINA_API_KEY="..."

# 5. 启动
make run                        # 等价于 go run ./cmd/gateway --config configs/config.yaml
```

服务默认监听 `:8080`，启动成功会输出 `网关已启动 addr=...`。

## API 示例

所有端点都需要 `Authorization: Bearer <gateway-key>` 与 JSON 请求体。

### Chat completions（流式 / 非流式皆可）

```bash
curl -N http://localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: user-42" \
  -d '{
    "model": "gpt-4o",
    "stream": true,
    "messages": [{"role": "user", "content": "你好！"}]
  }'
```

`X-Session-ID` 会把这次对话固定到首次命中的 deployment；只要 TTL 没过、deployment 没进入冷却，相同 ID 的后续请求都会落到同一个上游。

### Embeddings

```bash
curl http://localhost:8080/v1/embeddings \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "text-embedding-ada-002",
    "input": ["你好，世界", "第二句话"]
  }'
```

### Rerank（Jina-first，形状向 Cohere 看齐）

```bash
curl http://localhost:8080/v1/rerank \
  -H "Authorization: Bearer $GW_KEY_APP_A" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "jina-reranker-v2",
    "query": "什么是可观测性？",
    "documents": ["日志是事件", "指标是聚合", "猫很可爱"],
    "top_n": 2
  }'
```

### 健康检查与指标

```bash
curl http://localhost:8080/healthz       # → {"status":"ok"}
curl http://localhost:8080/metrics       # Prometheus 文本格式
```

## 配置

`configs/config.example.yaml` 是配置的权威来源，里面有详细注释。最小配置形状如下：

```yaml
server:
  listen: ":8080"
  read_timeout: 30s
  write_timeout: 300s
  shutdown_timeout: 10s

auth:
  keys:
    - id: app-a
      value: "${GW_KEY_APP_A}"
      allow_models: ["gpt-4o", "text-embedding-ada-002", "jina-reranker-v2"]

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
    upstream_model: "gpt-4o-prod"        # Azure 真实 deployment name
    api_key: "${AZURE_OPENAI_KEY_EASTUS}"
    weight: 3
    capabilities: ["chat_completions", "streaming"]
    cooldown: 60s
    max_fails: 5
    timeout: 120s

retry:
  max_attempts: 3
  retry_statuses: [429, 500, 502, 503, 504]

observability:
  metrics_enabled: true
  metrics_path: /metrics
  request_id_header: X-Request-ID

body:
  max_size: 10MB
```

核心概念：

| 术语              | 含义                                                                 |
| ----------------- | -------------------------------------------------------------------- |
| `ModelAlias`      | 对外稳定的公开模型名，客户端放在 `model` 字段里                      |
| `Deployment`      | 具体的上游执行目标（例如某个地区的某个 Azure deployment）            |
| `Provider`        | 上游协议族（`azure_openai`、`jina`）                                 |
| `EndpointFamily`  | 入口契约：`chat_completions`、`embeddings`、`rerank`                 |
| `Capabilities`    | 一个 deployment 支持的能力（`chat_completions`、`streaming` 等）     |

配置里 `${VAR}` 形式的环境变量在加载时从真实进程环境展开。**不会自动读取 `.env`**，需要的话自己 `source .env.local`。

## 开发

```bash
make run     # go run ./cmd/gateway
make test    # go test ./...
make vet     # go vet ./...
make lint    # golangci-lint run
make build   # → bin/gateway
```

单测与集成测试覆盖了：鉴权成功 / 失败、模型 ACL、alias → deployment 路由、粘性 session 行为、`429` 触发冷却与重试、SSE 透传等。提 PR 前请先跑 `go test ./...`。

## 路线图

Phase 2+ 候选方向（未承诺，顺序非严格）：

- OpenAI `Responses API` 入口
- Anthropic provider，同时提供 OpenAI 兼容入口与 native `messages` 入口
- 持久化配额、预算、按 key 用量统计
- 管理面（key / model / deployment 维护）
- 更精细的过载保护（每 deployment 并发上限、熔断器）

## 许可证

采用 [MIT License](./LICENSE) 发布，© 2026 KaiFan Yu。

## 致谢

构建在 Go 标准库、[`prometheus/client_golang`](https://github.com/prometheus/client_golang) 与 [`gopkg.in/yaml.v3`](https://gopkg.in/yaml.v3) 之上。表面形状参考了 [LiteLLM](https://github.com/BerriAI/litellm) 与 [Portkey](https://github.com/Portkey-AI/gateway)，但裁剪到最小可用核心。
