# 执行摘要

## 任务目标

根据审查报告，补齐 Phase 1 实施计划里尚未写实的关键遗漏与次要遗漏。

## 执行步骤

1. 对照审查报告逐条核对实施计划。
2. 保留已经确认无误的结构，不推翻既有计划。
3. 将遗漏补到三类位置：
   - 配置模型
   - 关键实现策略
   - 对应 Task 的完成标准
4. 重点补齐：
   - 流式 usage 提取策略
   - graceful shutdown
   - session 清理
   - `503` / `413` / `415` 等错误映射
   - request id 生成与传播
   - `Retry-After` 与 cooldown 的关系
   - body size limit 的实现归属
   - 中间件顺序、非流式透传、Makefile、URL 拼接、weight 约束

## 关键决策

- `weight <= 0` 定义为配置错误，启动直接失败
- `no_available_deployment` 明确映射为 `503`
- body 超限明确映射为 `413`
- 非 JSON `Content-Type` 明确映射为 `415`
- request id 采用“优先复用 `X-Request-ID`，缺失则生成并回写”
- SSE 采用“透传 + 最终 chunk usage 窥探”策略
- `Retry-After` 参与 cooldown 计算，取 `max(config.cooldown, retry-after)`

## 结果总结

这轮补充后，Phase 1 实施计划已经从“方向正确但细节仍需临场补”收敛成更接近“可直接照着实现”的版本。关键风险点现在都已经落到了配置说明、实现策略或 Task 完成标准中。
