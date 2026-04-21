# Phase 1 实施计划审查报告

## 审查范围

- 架构规划：`plan/architecture/2026-04-21_gateway_architecture_plan.md`
- 实施计划：`plan/architecture/2026-04-21_phase1_implementation_plan.md`
- 探索文档：`explore/architecture/2026-04-21_ai_gateway_design_doc_understanding.md`
- 全部执行摘要（6 篇）
- CLAUDE.md 第 8 节"契约来源与优先级"

## 结论

**计划已就绪，可以开工。**

初版审查提出 8 个关键遗漏和 6 个次要遗漏。经过两轮修订后，全部遗漏均已在实施计划中得到覆盖。当前版本的计划在架构方向、实施细节、配置模型、错误处理、可观测性策略上均已对齐，不存在阻塞开工的缺口。

> **修订记录**：
> - 第一版：提出 8 个关键遗漏 + 6 个次要遗漏。
> - 第二版：撤回"Azure `api-version` 参数未定义"（CLAUDE.md 8.2 节已明确统一 v1 路径下默认不需要）。剩余 7 个关键遗漏 + 6 个次要遗漏。
> - 第三版（当前）：实施计划已更新，全部 13 个遗漏均已解决。结论变更为"可以开工"。

## 核心发现

### 架构层面：无遗漏

以下方面已覆盖充分：

- EndpointFamily 抽象预留
- Provider / ModelAlias / Deployment 四层领域模型
- 鉴权边界（入站 gateway key / 出站 provider key 分离）
- 重试策略与冷却逻辑基本框架
- 配置与环境变量分离
- 技术栈选择（标准库优先、不引 gin/cobra）
- 后续 Phase 2-4 衔接点

### 实施层面：全部遗漏已解决

初版提出的 7 个关键遗漏和 6 个次要遗漏，均已在实施计划最新版中得到覆盖。详见下方"详细内容"中每项的解决状态。

### 契约来源规则：已补充

CLAUDE.md 新增第 8 节 + 实施计划新增"契约来源与冻结边界"章节，明确了：

- 对外契约以 OpenAI 官方 HTTP API 文档为准
- 对上游契约以 Azure 统一 `/openai/v1/` 文档为准
- 证据优先级分 5 层，SDK 和第三方项目优先级最低
- Phase 1 只解析路由与观测必需字段，其余透传

---

## 详细内容

## 一、关键遗漏（Phase 1 必须补）

### ~~1. Azure `api-version` 参数未定义~~ [已撤回]

> 已撤回。当前项目走统一 `.../openai/v1/` 路径，该路径下 `api-version` 默认不是必填项。详见 CLAUDE.md 第 8.2 节。

### 2. 流式响应中的 Token 提取策略缺失 → **已解决**

> 实施计划第 4 节新增"最终 chunk 窥探"策略；第 10 节补充非流式 usage 提取；Task 7 完成标准新增流式 usage 窥探。

### 3. Graceful Shutdown 未出现在任务中 → **已解决**

> 实施计划新增第 13 节 Graceful Shutdown 规范；Task 1 完成标准新增 `signal.NotifyContext` + `srv.Shutdown(ctx)`。

### 4. Session Store 内存回收策略缺失 → **已解决**

> 配置字段说明补充 `session_ttl` 后台定时清理要求；Task 5 目标新增"过期 session 清理"；完成标准新增清理机制验证。

### 5. 所有 Deployment 同时进入 Cooldown 的兜底处理 → **已解决**

> 错误归一化策略明确 `no_available_deployment` -> `503`；Task 5/6 完成标准均已覆盖。

### 6. Trace ID / Request ID 的生成与传播策略 → **已解决**

> 实施计划新增第 8 节 Request ID / Trace ID 策略；配置新增 `request_id_header`；Task 8 完成标准覆盖生成、复用、回写。

### 7. `Retry-After` Header 应用于 Cooldown 时长 → **已解决**

> Task 5 完成标准新增 `max(config.cooldown, retry-after)`；Task 7 完成标准新增读取 `Retry-After`。

### 8. Body Size 限制没有对应实现任务 → **已解决**

> 错误归一化新增 `413`；Task 6 目标新增 body size 限制、完成标准新增 `io.LimitReader`。

---

## 二、次要遗漏 → **全部已解决**

| 项目 | 解决方式 |
|---|---|
| 中间件链顺序 | 实施计划新增第 9 节，固定 `observe -> recover -> auth -> handler`；Task 8 完成标准覆盖 |
| Content-Type 校验 | 实施计划新增第 12 节；错误归一化新增 `415`；Task 6 完成标准覆盖 |
| 非流式响应路径 | 实施计划新增第 10 节；Task 7 完成标准新增"正确处理普通 JSON 响应路径" |
| Makefile / 开发脚本 | Task 1 文件列表新增 `Makefile`；完成标准新增 `run`/`test`/`lint`/`vet` 目标 |
| Azure URL 拼接细节 | 实施计划新增第 11 节，明确 `base_url` 归一化和路径拼接规则；Task 7 完成标准覆盖 |
| weight=0 处理 | 配置字段说明明确"weight 必须为正整数，<=0 启动失败"；Task 2 校验覆盖 |
