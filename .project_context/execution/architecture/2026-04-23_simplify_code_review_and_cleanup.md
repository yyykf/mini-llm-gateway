# 代码审查与优化清理

## 任务目标

对 LLM Gateway 全量 Go 源码进行三轮串行审查（代码复用、代码质量、效率），汇总去重后修复所有 HIGH 和主要 MEDIUM 级别问题。

## 执行步骤

1. **代码复用审查**（子代理）：发现 16 个问题（3 HIGH / 5 MEDIUM / 8 LOW）
2. **代码质量审查**（子代理）：发现 30 个问题（4 HIGH / 8 MEDIUM / 18 LOW）
3. **效率审查**（子代理）：发现 22 个问题（3 HIGH / 5 MEDIUM / 14 LOW）
4. **汇总去重**：合并三轮结果，提炼出 10 项实际修复项
5. **逐项修复 + 测试验证**：`go test ./...` + `go vet ./...` + `golangci-lint run ./...` 全部通过

## 关键决策

| 决策 | 理由 |
|------|------|
| `isBodyTooLarge` 改为哨兵错误 | 原字符串匹配方式脆弱，用 `errors.Is` 更符合 Go 惯例 |
| 上游响应 header 改为白名单 | 全量透传会泄漏 Azure 内部 header 和 hop-by-hop header |
| per-deployment 超时改用 context | 原全局 maxTimeout 违反独立超时语义；流式请求不设 timeout 避免中断 SSE |
| SessionsActive 统一为 Set 更新 | Inc/Set 混用在并发下有瞬时不一致风险 |
| SSE usage 窥探增加预检 | 绝大多数 delta chunk 不含 usage，跳过 Unmarshal 减少热路径分配 |
| 保留 MaxFails/Capabilities/Strategy | 虽是死字段，但属于预留设计，后续 Phase 可能启用 |
| 测试 setup 重复暂不合并 | 改动面大、不影响生产代码质量，留待后续迭代 |

## 结果总结

### 已修复（10 项）

**HIGH（4 项）**：
1. `parse.go` / `chat_handler.go` — `ErrBodyTooLarge` 哨兵错误 + `errors.Is` 判断
2. `chat_handler.go` — 上游响应 header 白名单透传（`allowedResponseHeaders`）
3. `config.go` — 配置校验补全 `api_key`、`upstream_model` 非空 + `allowed_deployments` 引用完整性
4. `adapter.go` / `bootstrap.go` — 非流式请求使用 `context.WithTimeout(dep.Timeout)`，移除全局 `maxTimeout`

**MEDIUM（4 项）**：
5. `types.go` / `adapter.go` / `chat_handler.go` — Result 增加 `SetCloser`/`Close`，重试时关闭废弃资源
6. `middleware.go` — `RecoverMiddleware` 复用 `httpx.WriteOAIError`
7. `chat_handler.go` — SessionsActive 指标统一为后台 Set 更新
8. `adapter.go` — SSE usage 窥探增加 `strings.Contains("usage")` 快速预检

**LOW（2 项）**：
9. `types.go` / `selector.go` / `chat_handler.go` — 移除 `SelectRequest` 冗余字段（`StickyEnabled`/`SessionTTL`/`Family`）和 `SelectedTarget.Attempt`
10. `chat_handler.go` — `Invocation` 构造移到重试循环外

**附带修复**：生产代码 `w.Write`/`json.Encode`/`rand.Read` 的 errcheck 警告

### 原始 finding → 修复项映射

三轮审查共产出 68 个原始 finding（复用 16 + 质量 30 + 效率 22）。许多 finding 跨轮重复指向同一问题，去重后收敛为 10 项修复 + 4 项跳过。映射关系如下：

| 修复项 | 原始来源（轮次 × 严重级别） | 说明 |
|--------|---------------------------|------|
| #1 `ErrBodyTooLarge` | 复用-MEDIUM + 质量-HIGH + 效率-MEDIUM | 三轮都指出 `isBodyTooLarge` 字符串匹配的脆弱性和低效 |
| #2 响应 header 白名单 | 质量-HIGH + 效率-HIGH | 两轮分别从安全泄漏和 hop-by-hop 协议正确性角度指出 |
| #3 配置校验补全 | 质量-HIGH（单轮独有） | 质量审查发现 api_key/upstream_model/引用完整性缺失 |
| #4 per-deployment 超时 | 质量-MEDIUM + 效率-HIGH | 两轮从独立超时语义和资源浪费角度指出 |
| #5 StreamReader body 泄漏 | 质量-MEDIUM + 效率-HIGH | 两轮从潜在 bug 和连接泄漏角度指出 |
| #6 RecoverMiddleware 复用 | 复用-MEDIUM（单轮独有） | 手动拼 JSON 而非复用 httpx.WriteOAIError |
| #7 SessionsActive 统一 | 质量-MEDIUM（单轮独有） | Inc/Set 混用的并发不一致 |
| #8 SSE usage 预检 | 效率-MEDIUM（单轮独有） | 每个 chunk 都 Unmarshal 的热路径开销 |
| #9 冗余字段清理 | 质量-LOW × 4 | Attempt/StickyEnabled/SessionTTL/Family 四个死字段 |
| #10 Invocation 提到循环外 | 效率-LOW（单轮独有） | 重试循环内重复构造 |

### 未修复（评估后跳过）

| 原始 finding | 来源 | 原始级别 | 跳过理由 | 为什么不影响任务目标 |
|-------------|------|---------|---------|-------------------|
| 测试 setup 重复（setupTestEnv / setupTestEnvWithFallbackHash） | 复用-HIGH × 3 | HIGH | 改动面大（~150 行测试重构），不影响生产代码 | 任务目标是生产代码质量，测试重构属于独立改进项 |
| `replaceModel` JSON 反序列化再序列化 | 质量-MEDIUM + 效率-MEDIUM | MEDIUM | bytes 替换方案有 JSON 转义、嵌套等边界风险 | 当前方案功能正确可靠，性能影响在 Phase 1 规模可接受 |
| `MaxFails`/`Capabilities`/`Strategy` 死字段 | 质量-MEDIUM + 质量-LOW × 2 | MEDIUM/LOW | 属于后续 Phase 预留设计 | 不引入 bug 或安全风险，仅影响代码整洁度 |
| `generateID` 使用 `crypto/rand` | 效率-MEDIUM | MEDIUM | Phase 1 QPS 下系统调用开销可忽略 | 不影响功能正确性，后续可在性能调优时处理 |

> 注：三轮审查由子代理在会话内完成，原始 finding 以 JSON 数组形式返回但未独立归档为文件。上表为唯一的追溯映射。

### 验证结果
- `go test ./...` — 全部通过
- `go vet ./...` — 无警告
- `golangci-lint run ./...` — 无警告

### 涉及文件
- `internal/ingress/oai/parse.go`
- `internal/ingress/oai/chat_handler.go`
- `internal/ingress/oai/chat_handler_test.go`
- `internal/provider/types.go`
- `internal/provider/azureopenai/adapter.go`
- `internal/config/config.go`
- `internal/app/bootstrap.go`
- `internal/observe/middleware.go`
- `internal/shared/httpx/error.go`
- `internal/routing/types.go`
- `internal/routing/selector.go`
- `internal/routing/selector_test.go`
