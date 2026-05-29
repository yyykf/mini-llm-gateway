# README Banner

## 任务目标

为项目 GitHub 首页增加一张可视化 banner，让 README 第一屏更直观地表达 `mini-llm-gateway` 的定位。

## 执行步骤

- 从 `origin/main` 创建新分支 `codex/add-readme-banner`。
- 使用生成式图片创建基础网关视觉图，并在本地确定性叠加项目标题与能力标签。
- 将最终图片保存到 `docs/assets/mini-llm-gateway-banner.png`。
- 在 `README.md` 与 `README.zh-CN.md` 顶部 badge 下方引用同一张 banner。

## 关键决策

- 使用项目内图片文件，而不是外链，避免 README 展示依赖外部图片服务。
- 图片内文字由本地脚本渲染，避免生成式图片出现拼写错误。
- banner 只表达网关、路由、鉴权、故障切换与可观测性，不改变运行时代码。

## 结果总结

已完成 README 首页 banner 资产与中英文 README 引用更新。
