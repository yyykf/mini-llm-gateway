---
paths:
  - "internal/ingress/**"
---

# Ingress 实现规则

## 已实现的入口族

- `chat_completions`（`internal/ingress/oai`）
- `embeddings`（`internal/ingress/oai`）
- `rerank`（`internal/ingress/cohere`）

保留的扩展点（尚未实现）：`responses`、`messages`。

## 请求处理

- 所有 `chat/completions` 请求必须先缓存 body
- 缓存 body 的用途：
  - 解析 `model`
  - 解析 `stream`
  - 提取 fallback session hash
  - 重试复用

## Session ID 优先级（仅 chat）

1. `X-Session-ID`
2. 明确开启时，基于请求体生成 fallback hash
3. 都没有则不做粘性

## 重试与冷却

- `429`：该 deployment 立即进入 Cooling，当前请求切换其他候选 deployment
- 部分 `5xx` / timeout：允许重试
- 无可用 deployment：返回**清晰错误**，而不是静默降级

## Streaming（仅 chat）

- SSE 采用透传策略
- 不要为了"统一格式"重组业务 chunk
- 写出后立即 `Flush`
- 必要时补 `X-Accel-Buffering: no`
