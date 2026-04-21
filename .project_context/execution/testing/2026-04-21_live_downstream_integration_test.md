# Live Downstream Integration Test

## 任务目标

为 `llm-gateway` 增加一个可重复执行的真实下游集成测试入口，并使用指定下游服务验证 `gpt-5.4` 的非流式和流式 `chat/completions` 主链路。

## 执行步骤

1. 检查仓库现有测试与装配代码，确认现有 `TestE2E_*` 仅使用 `httptest` 假上游，未覆盖真实下游。
2. 在线探测目标服务，确认 `https://new-api.new-api.orb.local/v1/models` 可访问且存在 `gpt-5.4`。
3. 在线探测最小 `POST /v1/chat/completions` 请求，确认服务返回 200，说明仓库 adapter 可按 OpenAI 风格 `/v1/chat/completions` 调用。
4. 新增 `internal/ingress/oai/chat_handler_integration_test.go`，通过 `integration` build tag 和环境变量驱动真实下游测试。
5. 先执行 `go test ./...` 验证基线，再执行 `go test -tags=integration ./internal/ingress/oai -run '^TestIntegration_' -v` 验证真实下游。

## 关键决策

- 不把真实密钥写入仓库，统一通过环境变量注入：
  - `LLM_GATEWAY_IT_BASE_URL`
  - `LLM_GATEWAY_IT_API_KEY`
  - `LLM_GATEWAY_IT_MODEL`
- 测试文件使用 `//go:build integration`，避免污染日常 `go test ./...`。
- 考虑到用户给的是服务根域名，而当前 adapter 需要 `/v1/` 基路径，测试内增加 base URL 归一化逻辑：
  - 若传入根地址，则自动补成 `.../v1/`
  - 若已传入 `/v1` 或 `/openai/v1`，则仅补尾部斜杠
- 真实下游测试只做单 deployment、单次尝试，避免失败时重复消耗真实 quota。

## 结果总结

- 基线测试通过：`go test ./...`
- 真实下游测试通过：
  - `TestIntegration_LiveChatCompletion`
  - `TestIntegration_LiveStreaming`
- 实测结果：
  - 非流式请求返回 `200`
  - 流式请求返回 `200`
  - 服务返回标准 `chat.completion` 结构
  - 流式响应包含 SSE `data:` chunk 和 `[DONE]`
- 一次非流式真实请求延迟约 `16.9s`
- 一次流式真实请求延迟约 `1.1s`
