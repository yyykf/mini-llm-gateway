# 双提案完整审查与端到端验证（add-embeddings-ingress / add-rerank-ingress-jina）

## 审查范围

- OpenSpec changes：
  - `openspec/changes/add-embeddings-ingress/`
  - `openspec/changes/add-rerank-ingress-jina/`
- 验证维度：
  - **Completeness**：tasks 完成度、spec 要求是否都有代码痕迹
  - **Correctness**：实现行为是否满足 spec 各 scenario
  - **Coherence**：design 决策是否在代码中得到落实，命名与结构是否一致
- 验证手段：
  - `go vet ./...` / `go test ./...` / `golangci-lint run`
  - `openspec validate --strict`
  - 直连 Jina 真链路（已提供 `JINA_API_KEY`）
  - 网关 + 本地 mock Jina 上游的进程内 e2e（覆盖代码与配置链路）

## 结论

**All checks passed. Ready for archive.**

两个 OpenSpec change 在质量维度上完整、正确、与 design 决策一致；静态检查、单测、lint、严格校验全部通过；端到端 15 个关键场景在网关+真实/模拟上游组合验证下行为符合 spec。仅有的发现都是 SUGGESTION 级别，不阻塞归档。

| Dimension    | Status                                                                 |
|--------------|------------------------------------------------------------------------|
| Completeness | 43/43 tasks 全部完成；2 个 change 的 12 个 Requirement 均有代码实现痕迹 |
| Correctness  | 15 个端到端 scenario 全部满足 spec；指标/日志字段齐全                  |
| Coherence    | design 决策在代码中得到落实；唯一不对称的 helper 位置在允许范围内      |

## 核心发现

### CRITICAL：无

### WARNING：无

### SUGGESTION-1（已修复）：两个 ingress 包的 helper 物理位置不对称

- 修复内容：把 `modelSupportsFamily` / `filterByCapability` 从 `internal/ingress/oai/embeddings_handler.go` 移到 `internal/ingress/oai/handlers_common.go`，与 cohere 包对称。
- 验证：`go vet ./...` / `go test ./...`（全包通过，无 cache 重跑）/ `golangci-lint run` 全部通过。

### SUGGESTION-2（已修复）：两个 change 走完 archive 流程并同步 main specs

- 操作：
  - `openspec archive -y add-embeddings-ingress` → `openspec/changes/archive/2026-05-26-add-embeddings-ingress/`，同步生成 `openspec/specs/embeddings-ingress/spec.md`（7 requirements）
  - `openspec archive -y add-rerank-ingress-jina` → `openspec/changes/archive/2026-05-26-add-rerank-ingress-jina/`，同步生成 `openspec/specs/rerank-ingress/spec.md`（8 requirements）
- 验证：`openspec list` 显示无 active changes；`openspec validate --specs --strict` 全部通过。

## 详细内容

### 1. Completeness

#### 1.1 任务完成度

| change                       | tasks 总数 | 完成 |
|------------------------------|-----------|------|
| add-embeddings-ingress       | 20        | 20   |
| add-rerank-ingress-jina      | 23        | 23   |

两份 `tasks.md` 全部勾选完成。

#### 1.2 Requirement 实现痕迹

针对每个 Requirement，grep 关键代码符号，确认实现存在：

| Requirement                                  | 代码证据                                                                 |
|----------------------------------------------|--------------------------------------------------------------------------|
| 暴露 `/v1/embeddings` OpenAI 兼容入口          | `bootstrap.go:177` 注册路由；`oai/embeddings_handler.go` 完整 handler   |
| 暴露 `/v1/rerank` Jina-first 入口             | `bootstrap.go:178` 注册路由；`cohere/rerank_handler.go` 完整 handler    |
| Bearer key 鉴权 + 模型授权                    | 两个 handler 都调用 `Validator.Validate` 与 `caller.CanAccess`           |
| Endpoint family / capability 校验             | `modelSupportsFamily` 与 `filterByCapability` 三个 handler 全覆盖        |
| Azure adapter path 分发                       | `azureopenai/adapter.go:40 pathForFamily` 区分 chat/embeddings           |
| Jina adapter `/rerank` path                   | `jina/adapter.go:43 pathForFamily` 仅识别 rerank                         |
| 上游 model 替换为 `upstream_model`            | `jina/adapter.go:104 replaceModel`、`azureopenai/adapter.go` 同函数      |
| Adapter map 多 provider 装配                  | `bootstrap.go:91-94` 装配；`bootstrap.go:99-103` 启动期校验              |
| 启动期 provider 未实现报错                    | `bootstrap.go:101 fmt.Errorf("deployment %q 引用了未实现的 provider %q")` |
| 路由 / 冷却 / 重试                            | 三个 handler 共享 `Selector` + `ReportFailure` + `excludeIDs` 链路       |
| 流式与 sticky 不适用                          | embeddings/rerank handler 均不持有 `Sessions` 字段                       |
| 可观测性（指标 + 日志含 family）              | `RequestsTotal/RequestDuration/TokensPrompt/RetryTotal` + 日志含 family  |

### 2. Correctness

#### 2.1 静态/单测/lint/openspec strict

```
go vet ./...                           ── 通过（无输出）
go test ./...                          ── 全包通过（13 包，~30s，无 cache）
golangci-lint run                      ── 通过（无 issue）
openspec validate add-embeddings-ingress --strict   ── valid
openspec validate add-rerank-ingress-jina --strict  ── valid
```

#### 2.2 直连真实 Jina（验证上游契约 + key）

请求：`POST https://api.jina.ai/v1/rerank` with `Authorization: Bearer jina_f632...`

```
HTTP=200, ELAPSED=0.875s
response = {
  "model": "jina-reranker-v2-base-multilingual",
  "object": "list",
  "usage": {"total_tokens": 59},
  "results": [
    {"index": 0, "relevance_score": 0.83973396},
    {"index": 1, "relevance_score": 0.16238002}
  ]
}
```

完全符合 spec 中"Jina-first 强承诺字段"。

#### 2.2bis 网关 → 真实 Jina 上游 e2e

用 `/tmp/llm-gateway-real-jina.yaml` 把网关 `deployments[0].base_url` 设为 `https://api.jina.ai/v1/`，
注入真实 `JINA_API_KEY`，跑 happy path：

```
HTTP=200, ELAPSED=1.0s
response = {
  "model": "jina-reranker-v2-base-multilingual",
  "object": "list",
  "usage": {"total_tokens": 48},
  "results": [
    {"index": 0, "relevance_score": 0.6071974, "document": "code4j 在跑提案验证"},
    {"index": 2, "relevance_score": 0.04672496, "document": "Phase 1 三条链路已到位"}
  ]
}
gateway log = {
  "msg": "请求完成",
  "request_id": "real-jina-1",
  "caller_id": "verify-key",
  "model_alias": "jina-reranker-v2",
  "deployment_id": "jina-rerank-v2-default",
  "family": "rerank",
  "status_code": 200,
  "latency_ms": 984
}
```

验证点：
- 网关 → adapter → 真 Jina 上游全链路打通
- `replaceModel` 把 `jina-reranker-v2`（alias）替换为上游 `jina-reranker-v2-base-multilingual`
- `top_n=2` 透传生效（响应只有 2 个 result，第 1 个"今天天气很好"被排除）
- `return_documents=true` 透传生效（响应里带回 document 内容）
- relevance_score 真实排序符合语义：`code4j 在跑提案验证 0.607 > Phase 1 已到位 0.047`
- `usage.total_tokens=48` 已在 `gateway_tokens_prompt_total` 指标上累加

#### 2.3 网关 + 本地 mock Jina 进程内 e2e

启动 `/tmp/llm-gateway-verify` 二进制（由 `cmd/gateway` 编译），配置含两个 jina mock deployment + 一个 azure embeddings mock deployment，注入真实 `JINA_API_KEY`。

| # | scenario                            | 期望                              | 实际                                | 结果 |
|---|-------------------------------------|-----------------------------------|-------------------------------------|------|
| 1 | happy path /v1/rerank               | 200 + 透传响应                    | 200，response 形状一致              | ✓    |
| 2 | 缺 model                            | 400 invalid_request               | 400 invalid_request                 | ✓    |
| 3 | 错误 bearer                         | 401 invalid_api_key               | 401 invalid_api_key                 | ✓    |
| 4 | 非 JSON Content-Type                | 415 unsupported_media_type        | 415 unsupported_media_type          | ✓    |
| 5 | model 非字符串                      | 400 invalid_request               | 400 invalid_request                 | ✓    |
| 6 | alias 未在 allow_models             | 403 model_not_allowed             | 403 model_not_allowed               | ✓    |
| 7 | 全部 deployment 429                 | 503 no_available_deployment       | 503，且 retry 计数双 deployment 各 1 | ✓    |
| 8 | rerank alias 走 /v1/embeddings      | 404 model_not_found（family 错配）| 404 model_not_found                 | ✓    |
| 9 | embeddings alias 走 /v1/rerank      | 404 model_not_found（family 错配）| 404 model_not_found                 | ✓    |
| 10| embeddings 实际上游 path            | 上游收到 `/v1/embeddings`         | mock 日志显示 `POST /v1/embeddings` | ✓    |
| 11| 上游 Authorization 头               | `Bearer <dep.api_key>`            | mock 日志显示真实 Jina key          | ✓    |
| 12| 上游 model 替换为 upstream_model    | `jina-reranker-v2-base-multilingual` | mock 日志确认                   | ✓    |
| 13| body 超过 10MB                      | 413 body_too_large                | 413 body_too_large                  | ✓    |
| 14| X-Session-ID 不写 session           | `sessions_active=0`               | 始终 0                              | ✓    |
| 15| 指标完整                            | requests/duration/retry/tokens    | 4 类指标全部记录                    | ✓    |

#### 2.4 日志结构

`slog` 输出包含 spec 要求的所有字段：

```json
{
  "msg": "请求完成",
  "request_id": "verify-happy-1",
  "caller_id": "verify-key",
  "model_alias": "jina-reranker-v2",
  "deployment_id": "jina-rerank-mock-a",
  "family": "rerank",
  "status_code": 200,
  "latency_ms": 16
}
```

429 切节点的两次 attempt 在日志中按顺序记录，deployment_id 分别落到 mock-b 与 mock-a，确认 `excludeIDs` 机制生效。

### 3. Coherence

#### 3.1 Design 决策 → 代码

| design 决策                                                | 代码位置                                                                       | 是否落实 |
|-----------------------------------------------------------|-------------------------------------------------------------------------------|----------|
| D1（emb）按 family 分支选 path，不新建 adapter            | `azureopenai/adapter.go:54 pathForFamily(inv.Family)`                          | ✓        |
| D2（emb）新增 `EndpointEmbeddings` 常量                   | `catalog/model.go:11`                                                          | ✓        |
| D3（emb）handler 独立成文件                                | `oai/embeddings_handler.go`                                                    | ✓        |
| D4（emb）仅解析 `model` 字段                              | `oai/parse.go ParseEmbeddingsBody`                                             | ✓        |
| D7（emb）routing 字段在 embeddings 模型下被忽略           | EmbeddingsHandler 不持有 Sessions                                              | ✓        |
| D1（rerank）Jina-first, Cohere-like 形状                  | spec.md 强承诺字段 = Jina `/v1/rerank` 实际字段                                | ✓        |
| D4（rerank）ingress 按对外协议族分包 `cohere/`            | `internal/ingress/cohere/`                                                     | ✓        |
| D5（rerank）jina adapter 与 azureopenai 平级、互不依赖    | `jina/adapter.go` 没有 import azureopenai 包                                   | ✓        |
| D6（rerank）adapter map 装配                              | `bootstrap.go:91 adapters := map[catalog.ProviderKind]provider.Adapter{...}`   | ✓        |
| D7（rerank）启动期校验 provider 已实现                    | `bootstrap.go:99-103`                                                          | ✓        |
| D7.1（rerank）chat handler 同步补 family/capability       | `oai/chat_handler.go:103/115`                                                  | ✓        |
| D9.1（rerank）只强校验 `model`，其余透传                  | `cohere/parse.go ParseRerankBody` 仅解析 model                                 | ✓        |
| D10（rerank）`usage.total_tokens → PromptTokens`          | `jina/adapter.go:121 extractUsageFromBody`                                     | ✓        |
| D13（rerank）上游 URL = `{base_url}/rerank`               | `jina/adapter.go:36 buildUpstreamURL`                                          | ✓        |

#### 3.2 包/文件命名

- `internal/provider/{azureopenai,jina}/`：按上游协议来源分包，命名维度一致
- `internal/ingress/{oai,cohere}/`：按对外协议族分包，命名维度一致
- 两个 ingress 包内部结构对称：`<handler>.go` / `<handler>_test.go` / `parse.go` / `parse_test.go` / `handlers_common.go`
- 唯一不对称见 SUGGESTION-1：oai 包的 `modelSupportsFamily/filterByCapability` 物理位置应迁移到 `handlers_common.go`

## 备注

- 本次验证用临时配置 `/tmp/llm-gateway-rerank-verify.yaml` 与 mock 上游 `/tmp/mock-jina.py`，进程结束后已关闭，不影响仓库
- 工作树仅 `configs/config.embedding-lb.yaml` 有未提交修改：把测试 alias 从 `embedding-lb-test` 改为 `text-embedding-ada-002`，与提案无关，是本地负载均衡测试场景的配置同步
- 真实 Jina API key 已经在直连 curl 与网关 mock 配置中分别验证可用；不在本报告中留存 key 值，敏感字符串只出现在执行命令中
