# Full Lint Errcheck Cleanup

## 任务目标

补齐测试代码里遗漏的错误返回值检查，让仓库重新满足 `golangci-lint run ./...` 全量通过，并把 2026-04-23 审查执行摘要中的 lint 结论恢复为真实状态。

## 执行步骤

1. 复跑 `golangci-lint run ./...`，确认剩余问题全部来自测试文件的 `errcheck`
2. 检查脏工作树，确认 `internal/ingress/oai/chat_handler_test.go` 已有用户/Claude 改动，避免覆盖现有会话指标相关调整
3. 在 `internal/provider/azureopenai/adapter_test.go` 补齐：
   - `json.Unmarshal(...)`
   - `json.NewEncoder(...).Encode(...)`
   - `w.Write(...)`
4. 在 `internal/ingress/oai/chat_handler_test.go` 补齐：
   - `json.NewEncoder(...).Encode(...)`
   - SSE chunk `w.Write(...)`
   - `io.ReadAll(...)`
   - `json.Unmarshal(...)`
   - `Hijack()` / `Close()`
5. 在 `internal/app/bootstrap_test.go` 补齐上游 mock 响应的 `Encode(...)` 错误处理
6. 运行 `gofmt -w` 格式化相关测试文件
7. 先跑受影响包测试，再跑全量 `golangci-lint run ./...`、`go test ./...`、`go vet ./...`
8. 更新 `.project_context/execution/architecture/2026-04-23_simplify_code_review_and_cleanup.md` 中的 lint 结论

## 关键决策

| 决策 | 理由 |
|------|------|
| 只改测试文件，不碰生产逻辑 | 本轮目标是补齐全量 lint，不应顺手改运行时行为 |
| 对 `chat_handler_test.go` 采用最小合并式修改 | 该文件已存在未提交改动，需要避免覆盖会话指标相关调整 |
| 把同类 ignored error 一次性清掉 | 避免修完当前报错后，再被下一批同类 `errcheck` 阻塞 |
| 同步回写原执行摘要 | 当前仓库状态已经变成“全量 lint 通过”，旧文案需要跟着收敛 |

## 结果总结

- 全量 `golangci-lint run ./...` 已通过
- `go test ./...` 已通过
- `go vet ./...` 已通过
- 当前 `2026-04-23_simplify_code_review_and_cleanup.md` 中关于 lint 的结论已与真实仓库状态保持一致

## 涉及文件

- `internal/provider/azureopenai/adapter_test.go`
- `internal/ingress/oai/chat_handler_test.go`
- `internal/app/bootstrap_test.go`
- `.project_context/execution/architecture/2026-04-23_simplify_code_review_and_cleanup.md`
