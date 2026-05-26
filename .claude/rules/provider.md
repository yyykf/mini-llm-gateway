---
paths:
  - "internal/provider/**"
  - "internal/app/bootstrap.go"
---

# Provider 装配规则

## 已装配的 provider adapter

- `azure_openai`：chat / embeddings
- `jina`：rerank

## 新增 provider 流程

新增 provider 时，必须在 `internal/app/bootstrap.go` 的 `adapters` map 中注册。

装配期会校验所有 deployment 引用的 provider 都有对应 adapter，未注册时**启动直接失败**——避免运行时 502 静默降级。

## Anthropic 预留原则

如果将来接入 Anthropic：

- 可以支持 OpenAI 兼容入口
- 也应预留 Anthropic native `messages` 入口
- 不要把 Claude 的所有原生能力都强制压平到 OpenAI 兼容协议中
