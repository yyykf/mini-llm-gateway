## 1. Catalog 与 provider 类型层

- [x] 1.1 在 `internal/catalog/model.go` 增加 `EndpointEmbeddings EndpointFamily = "embeddings"` 常量
- [x] 1.2 [P] 为 `internal/catalog/registry_test.go` 增加用例：模型声明 `embeddings` family 时正确返回 deployment 列表

## 2. Azure provider adapter 多 family 分发

- [x] 2.1 在 `internal/provider/azureopenai/adapter.go` 的 `Execute` 内基于 `inv.Family` 选择 path（`chat/completions` / `embeddings`），未知 family 返回明确错误 [Depends: 1.1]
- [x] 2.2 抽出私有 `pathForFamily(family) (string, error)` 函数；保持 `replaceModel`、超时、Retry-After、错误处理逻辑不变
- [x] 2.3 [P] 在 `internal/provider/azureopenai/adapter_test.go` 增加用例：
  - embeddings family 命中 `/embeddings` path 且不进入流式分支
  - embeddings 上游 `model` 字段被替换为 `upstream_model`
  - 未知 family 返回错误且不发出请求
  - embeddings 上游 429 返回 `RetryAfter` 与状态码透传 [Depends: 2.1, 2.2]

## 3. ingress 层：embeddings handler

- [x] 3.1 在 `internal/ingress/oai/parse.go` 新增 `ParseEmbeddingsBody(io.Reader, maxBodySize) (*ParsedEmbeddingsRequest, error)`，仅解析 `model` 字段，缺失或为空时返回 `ErrInvalidModel` 类错误；`RawBody` 完整保留以便透传 [Depends: 1.1]
- [x] 3.2 [P] 在 `internal/ingress/oai/parse_test.go` 增加 embeddings 解析用例：合法 / 缺 model / 空 model / Body 超限 / 非法 JSON [Depends: 3.1]
- [x] 3.3 新增 `internal/ingress/oai/embeddings_handler.go`，提供 `EmbeddingsHandler` 类型：
  - 字段对齐 chat：`Validator / Registry / Selector / Adapter / Metrics / MaxBodySize / RetryConfig`，**不**注入 `Sessions`
  - 实现 `ServeHTTP`：Content-Type 校验 → 鉴权 → 解析 → 模型授权 → 注册表查找 → 过滤具备 `embeddings` capability 的 deployment → 选 deployment → 调用 adapter（`Stream=false`，`Family=EndpointEmbeddings`）→ 处理 429 / 重试 / 冷却 → 写响应（白名单 header）
  - 不读取 sticky header / 不做 body hash / 不写 session store [Depends: 1.1, 2.1, 3.1]
- [x] 3.4 提取或复制 chat handler 的响应头白名单、`shouldRetry`、`writeResult` 中可复用的部分；优先「先复制再合并」原则，不强行抽象（KISS）[Depends: 3.3]
- [x] 3.5 [P] 在 `internal/ingress/oai/embeddings_handler_test.go` 添加单元 / 集成测试，覆盖 specs 中所有 scenario：
  - `200` 透传
  - 缺 `model` / 空 `model`
  - Content-Type 非 JSON
  - body 超限
  - 鉴权失败 / 模型未授权
  - alias 不支持 embeddings family
  - 无具备能力的 deployment
  - 部分 deployment 不具备能力时正确过滤
  - 上游路径为 `/embeddings`、上游 `model` 替换为 `upstream_model`
  - 上游 429 触发冷却 + 切节点重试
  - 网络错误触发冷却
  - 不可重试 4xx 透传
  - 请求带 `stream:true` 不进入流式分支
  - 请求带 `X-Session-ID` 不写 session store [Depends: 3.3]

## 4. Bootstrap 与配置

- [x] 4.1 在 `internal/app/bootstrap.go` 注册 `POST /v1/embeddings` 路由，注入 `EmbeddingsHandler`，复用 `Adapter` 与 `Selector` 实例 [Depends: 3.3]
- [x] 4.2 在 `internal/app/bootstrap_test.go` 中增加路由注册回归用例（确保 `/v1/embeddings` 在 mux 上能被匹配）[Depends: 4.1]
- [x] 4.3 更新 `configs/config.example.yaml`：新增一个 embeddings model 与 deployment 示例，并以 yaml 注释提示 embeddings 不使用 sticky / body hash / session_ttl [Depends: 1.1]

## 5. 文档与执行摘要

- [x] 5.1 在 `.project_context/execution/changes/add-embeddings-ingress/` 下，按完成节奏补充 `yyyy-MM-dd_task_<编号>_<描述>.md` 摘要（每个主要任务组完成时各一份）
- [x] 5.2 更新 `CLAUDE.md` 第 1 节 Phase 1 范围说明，将 embeddings 加入 MVP 已实现能力列表（仅当本 change 完整通过验证后再改）

## 6. 验证

- [x] 6.1 `go vet ./...` 通过
- [x] 6.2 `go test ./...` 全量通过 [Depends: 2.3, 3.5, 4.2]
- [x] 6.3 `golangci-lint run` 通过（仓库已经在用）
- [x] 6.4 用 `configs/config.example.yaml` 启动二进制，对 `POST /v1/embeddings` 做 happy-path curl 验证（可使用 mock 上游或真实 Azure deployment）[Depends: 4.1, 4.3]
- [x] 6.5 `openspec verify add-embeddings-ingress` 通过 [Depends: 6.2]
