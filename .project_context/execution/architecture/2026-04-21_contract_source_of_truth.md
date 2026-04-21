# 执行摘要

## 任务目标

将“接口契约到底以什么为准”正式写进项目规则和实施计划，避免后续实现时被 SDK 示例、第三方项目或 Azure 旧规则带偏。

## 执行步骤

1. 复核当前项目的主路径选择：
   - 对外：OpenAI Chat Completions
   - 对内：Azure unified `/openai/v1/`
2. 核对官方资料，确认 Azure 统一 v1 路径与旧式 Azure API 的差异。
3. 将“契约来源优先级”和“透传实现原则”写入：
   - `CLAUDE.md`
   - `phase1_implementation_plan.md`
4. 明确修正一个容易误判的点：
   - 统一 v1 路径下，`api-version` 不作为 Phase 1 默认必填项

## 关键决策

- 对外接口契约以 OpenAI 官方公开 HTTP API reference 为准
- 对上游 Azure 契约以 Microsoft 官方 unified `/openai/v1/` 文档为准
- SDK 示例和 SDK 源码只能做次级证据，不能拿来“钉死契约”
- 第三方网关项目和博客只能做参考，不能作为实现依据
- Phase 1 的实现原则是“透明代理 + 少量关键字段可见”，不是完全不关心协议

## 结果总结

当前仓库已经明确了契约判断的优先级和冻结边界。后续实现时，如果出现“官方 HTTP 文档”和“某个 SDK 示例”不一致的情况，默认应当信官方公开契约，而不是跟着 SDK 的局部实现细节走。
