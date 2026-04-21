# 执行摘要

## 任务目标

结合：

- 原始设计文档
- 你补充的兼容性、鉴权、模型抽象、统计诉求
- 官方文档与开源网关项目证据

先把网关架构方向规划清楚。

## 执行步骤

1. 回看上一轮对设计文档的理解。
2. 收集外部证据，重点核实：
   - Azure unified OpenAI v1 endpoint
   - Azure Responses API 真实能力边界
   - Anthropic OpenAI compatibility 的适用范围
   - LiteLLM / Portkey / openziti / One API 的常见模式
3. 对比三种架构方向：
   - Azure-first 直通型
   - OpenAI 兼容主入口 + Provider Adapter
   - 统一万能 IR-first
4. 选定第二种方案作为推荐方向。
5. 将规划文档落到 `.project_context/plan/architecture/`。
6. 按你的新要求把文档切成中文，并补充：
   - Anthropic 入口策略
   - Go 版本建议
   - 技术栈建议
   - Go 项目结构建议
   - Skill 调研结果

## 关键决策

- 以 OpenAI 兼容入口作为主产品契约。
- 将 Azure 兼容风格作为 ingress adapter，而不是把它写进核心路由模型。
- 应用侧使用网关自己的 Bearer key，provider 凭证只保存在服务端。
- 域模型按 `Provider -> ModelAlias -> Deployment` 设计，而不是 `Provider == Model`。
- 核心从现在开始就按 `EndpointFamily` 设计，避免 Responses API 和 Anthropic 后面逼着重构。
- Anthropic 不应被强制压成只有 OAI 兼容入口；后续应支持 OAI 兼容入口和 Anthropic native ingress 并存。
- 文档统一切换为中文。

## 结果总结

本轮形成的规划结论是：

这个项目应当做成一个 **Azure-first、但架构上 provider-agnostic 的 Go Gateway**。它对应用保持统一接入体验，对核心保持 endpoint family 抽象，对上游 provider 保持 native adapter 边界。

这能同时满足：

- 现阶段先做 Azure 的落地效率
- 后续补 Responses API 时不推翻核心
- 再后续补 Anthropic 时不把 Claude 特性压坏
