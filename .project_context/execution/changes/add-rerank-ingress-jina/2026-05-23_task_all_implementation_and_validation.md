# 2026-05-23 add-rerank-ingress-jina TDD 实现与验证

## 任务目标

按 OpenSpec change `add-rerank-ingress-jina` 完整实现：

- 暴露 `POST /v1/rerank` 入口，对外形状 Jina-first, Cohere-like
- 新增 `rerank` endpoint family、`jina` provider
- bootstrap 装配从单 adapter 升级为 `map[catalog.ProviderKind]provider.Adapter`
- chat handler 与 embeddings handler 在 family / capability 校验上对齐
- 配置示例新增 jina rerank deployment / alias

## 执行流程（TDD）

1. **修复 design 残留**：移除 `design.md:44` 入参列表中错放的 `usage?`
2. **catalog 常量**：先在 `registry_test.go` 加 `TestGetRerankModelAndJinaDeployment`（RED → 编译失败：未定义 `EndpointRerank` / `ProviderJina`），再在 `model.go` 加常量（GREEN）
3. **Jina adapter（新包）**：`internal/provider/jina/adapter_test.go` 覆盖 Kind / 路径 / Authorization / model 替换 / Retry-After 数字与非数字 / body 非 JSON 透传 / 非 rerank family 拒绝 / ctx 超时 → 实现 `adapter.go`（独立 helpers，不 import azureopenai）
4. **Cohere ingress（新包）**：`parse_test.go` 覆盖合法 / 缺 model / 空 model / 非 string model / 非 JSON / body 超限；`rerank_handler_test.go` 覆盖 happy / Content-Type / body 上限 / 鉴权 / 模型授权 / alias 未注册 / alias family 错配 / 无能力 deployment / capability 过滤 / 429 重试 / 全部耗尽 / 网络错误 / 不可重试 4xx / X-Session-ID 不入 store / 指标 / adapter map miss 502 / 透传未知字段 → 实现 `parse.go`、`handlers_common.go`、`rerank_handler.go`
5. **chat / embeddings handler adapter map 改造**：`ChatHandler.Adapter` → `Adapters map[catalog.ProviderKind]provider.Adapter`，`EmbeddingsHandler` 同步改造；`ChatHandler` 新增 `modelSupportsFamily(EndpointChatCompletions)` 与 `filterByCapability("chat_completions")`；测试 fixture 全量补 `Capabilities`，新增 family 错配 404 / 无 capable deployment 503 / 部分过滤 / adapter map miss 502 用例
6. **bootstrap 装配**：构建 `adapters` map、启动期校验 deployment.provider 存在、注入三个 handler、注册 `POST /v1/rerank` 路由；bootstrap_test 新增 rerank route 注册 / rerank happy / 未知 provider 启动失败 / 跨 provider 同进程路由 / chat 错配 jina deployment 503 防御
7. **配置示例**：`configs/config.example.yaml` 增 jina-reranker-v2 alias / jina-rerank-v2-default deployment，allow_models 列表加入 alias

## 关键决策

- **provider/jina 与 provider/azureopenai 平级、互不依赖**：遵循 design.md D5，~30 行样板 helper 复制而非抽象
- **ingress/cohere 与 ingress/oai 平级**：包名诚实反映对外协议族（OpenAI 兼容 vs Cohere-like），按 design.md D4 命名维度一致
- **请求体只强校验 `model`**：其余字段透传（CLAUDE.md 8.4 / design.md D9.1）
- **Usage 映射**：`PromptTokens = TotalTokens = jina.usage.total_tokens`，`CompletionTokens = 0`，让 `TokensPrompt` 指标在 rerank 维度有数可看（D10）
- **simplify 阶段**：删除 `RerankHandler` 结构体注释中"路由 provider 限定为 ProviderJina"的不实描述（实际由 Adapters map 决定）；补齐 `writeAuthError` default 分支的兜底注释

## 验证记录

| 项 | 结果 |
|----|------|
| `go vet ./...` | 通过 |
| `go test ./...` | 全部包通过（catalog / cohere / oai / jina / app 等） |
| `golangci-lint run` | exit 0，无 issue |
| `openspec validate add-rerank-ingress-jina --strict` | valid |
| 真实 Jina key 直连 curl | HTTP 200, 1.9s，响应含 `results[].index/relevance_score`、`usage.total_tokens`，wire format 一致 |
| 本地 mock 上游 gateway 进程内 e2e | 200 happy / 400 缺 model / 401 错 key，日志含 `family=rerank` `deployment_id=jina-rerank-v2-default` |
| simplify（reuse + quality + efficiency 三 agent 并行） | 采纳 2 项注释一致性修复，跨包重复 / 既有模式跳过 |
| codex `code-review-expert` 审查 | **PASS**，P0/P1 无，P2 仅一项跨 handler 既有可选改进，不阻塞 |

## 备注

- 本机 Go 进程对 `api.jina.ai`（系统 fake-ip 路由 198.18.x）直连失败但 curl 通；属本机代理/TUN 进程匹配问题，与网关代码无关。真实 wire format 通过单独 curl 直连 + 本地 mock 进程内 e2e 组合验证
- tasks.md 6.2（更新 CLAUDE.md Phase 1 范围）留待 PR 合入后单独提交，避免误把本 change 的范围说明写在自身实现 commit 中
