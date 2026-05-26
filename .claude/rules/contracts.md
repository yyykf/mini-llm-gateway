---
paths:
  - "internal/ingress/**"
  - "internal/provider/**"
---

# 契约来源与优先级

实现接口时必须区分三类契约：

1. **网关对外公开契约**
2. **网关对上游 provider 的真实契约**
3. **SDK 的语言级封装形式**

真正要盯死的是前两类，不是某个 SDK 的内部对象结构。

## 对外公开契约依据

| 入口 | 契约依据 |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI 官方公开 HTTP **Chat Completions** 文档 |
| `POST /v1/embeddings` | OpenAI 官方公开 HTTP **Embeddings** 文档 |
| `POST /v1/rerank` | Jina 官方 `/v1/rerank` 文档（形状向 Cohere 看齐） |

要求：

- 以公开 HTTP path / header / request body / response body / stream 事件格式为准
- 不以某个语言 SDK 的 helper API、builder 形式或本地类型定义为准
- 不因为第三方网关或旧示例代码而私自扩展或收缩字段语义

## 上游 provider 契约依据

- chat / embeddings → Microsoft 官方针对 **Azure OpenAI 统一 `/openai/v1/`** 的最新文档
- rerank → Jina 官方 `/v1/rerank` HTTP API 文档

关键约束：

- Azure 走统一 `.../openai/v1/` 路径
- `model` 字段传 Azure deployment name
- 统一 v1 路径下 `api-version` **默认不是必填**；旧资料里"每次请求必带 `api-version`"的说法不适用于当前路径
- 如果未来需要兼容非统一 v1 路径，应把 `api_version` 设计为**可选 override**，而不是引入"必填字段"

## 证据优先级

资料不一致时，按以下优先级判断：

1. Provider / 平台官方 API reference 与 lifecycle 文档
2. 官方 how-to / migration / supported-languages 文档
3. 官方 SDK 示例
4. 官方 SDK 源码
5. 第三方网关项目、博客、社区文章

第 5 层只能做参考，不能拿来"钉死契约"。

## 执行原则

- 对外遵循公开 HTTP 契约（OpenAI / Jina），对内遵循 provider 官方契约
- 只解析路由与观测必需字段，其余字段尽量透明透传
- 不对请求体做过度的字段白名单校验
- 不围绕某个 SDK 的对象结构写适配代码
- 重点读取：`model`、`stream`、fallback session hash 所需内容、最终 usage / cached token 信息
- 对未知字段保持透传
