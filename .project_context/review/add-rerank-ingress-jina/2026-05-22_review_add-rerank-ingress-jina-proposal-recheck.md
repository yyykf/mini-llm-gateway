# Review Add Rerank Ingress Jina Proposal Recheck

## 审查范围

- OpenSpec change: `openspec/changes/add-rerank-ingress-jina/`
- 本轮复核重点：
  - 上一轮 3 个主要 finding 是否已修正
  - `proposal.md` / `design.md` / `specs/rerank-ingress/spec.md` / `tasks.md` 是否仍有自相矛盾
  - OpenSpec strict validate 是否通过

## 结论

**可以进入实现前准备，但建议先顺手修掉 1 个小的文档残留。**

上一轮指出的 3 个主要问题已经基本解决：

1. Cohere `/v1/rerank` 完全同构的过满口径已经改为 `Jina-first, Cohere-like`。
2. `query/documents` 必填校验与“只解析 model”的冲突已经改为：网关只强校验 `model`，业务字段由上游 Jina 校验并透传错误。
3. 多 provider 引入后的 provider/family 错配风险已经补到 design、spec、tasks，尤其是 chat handler 需要补 family/capability 校验。

当前只剩一个轻量修正项：`design.md` 的 D1 把 `usage?` 写进了“入参强承诺”，但 usage 是响应字段，不应出现在入参列表。

## 核心发现

### Finding 1: `usage?` 被误列为 rerank 入参强承诺

- 位置：`openspec/changes/add-rerank-ingress-jina/design.md:44`
- 当前内容：
  - 入参强承诺：`model`、`query`、`documents`、`top_n?`、`return_documents?`、`usage?`
- 问题：
  - `usage` 是 Jina rerank 响应中的 token 统计字段，不是请求入参。
  - 同一段下一行已经写了出参强承诺：`usage.total_tokens?`，这才是正确位置。
  - `proposal.md` 与 `spec.md` 的描述整体是正确的，主要残留在 `design.md` 这一行。

判断：**轻微文档错误，建议修正后实现。**

建议：

- 将 `design.md:44` 改为：
  - 入参强承诺：`model`（必填，由网关强校验）、`query`、`documents`（string[] 或 `{text}[]`）、`top_n?`、`return_documents?`
- 保留 `design.md:45` 的 `usage.total_tokens?` 在出参强承诺中。

## 上一轮 Finding 复核

### 上一轮 Finding 1: Cohere `/v1/rerank` 同构口径过满

当前状态：**已修复**

- `proposal.md:7` 已改为 `Jina-first, Cohere-like`，并解释 Cohere 当前主推 `/v2/rerank`，不再宣称与 Cohere `/v1/rerank` 完全同构。
- `design.md:5-7` 已明确 Jina `/v1/rerank` 与 Cohere v1 并非严格同构。
- `spec.md:3-4` 已改成“暴露 Jina-first, Cohere-like 的 rerank 入口”。

### 上一轮 Finding 2: `query/documents` 必填要求与只解析 `model` 冲突

当前状态：**已修复**

- `proposal.md:17` 已明确网关仅强校验 `model`，`query/documents` 由 Jina 上游校验。
- `design.md:184-198` 已补 D9.1，解释为什么 parser 只校验 `model`。
- `spec.md:34-36` 已新增“缺业务必填字段时上游错误透传”场景。
- `tasks.md:25-26` 仍保持 parser 只解析 `model`，并补了 `model 非 string` 测试覆盖。

### 上一轮 Finding 3: 多 provider 只校验 provider 存在，不覆盖 provider/family 错配

当前状态：**已修复**

- `design.md:146-162` 已新增 D7.1，要求 chat handler 同步补 family / capability 校验。
- `spec.md:91-112` 已把多 provider 装配与 chat 错配场景写成明确 requirement/scenario。
- `tasks.md:50-65` 已将 chat / embeddings adapter map 改造与 chat family/capability 对齐列为任务。
- `tasks.md:74-79` 已补 bootstrap 层错配防御测试要求。

## 验证记录

- `openspec validate add-rerank-ingress-jina --strict`：通过
- `openspec status --change add-rerank-ingress-jina --json`：
  - `proposal`：done
  - `design`：done
  - `specs`：done
  - `tasks`：done

## 最终判断

- 是否可继续：**可以**
- 是否还有阻塞级问题：**没有**
- 是否建议马上实现：**可以，但先把 `design.md:44` 的 `usage?` 从入参列表移除**
- 本轮新增 finding：**1 个轻微文档错误**
