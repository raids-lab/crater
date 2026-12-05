---
name: crater-devel-release
version: 1.1.1
description: "Crater 发布（开发者侧）：Chart 开发、What's New 与 Release 文案、正式 tag 发布、CI 产物验证和 npm 暂存包人工审批交接。用户修改 charts/、准备更新公告或发布正式版本时使用；开始前须应用 crater-devel-shared。具体集群部署与 rollout 不属于本 Skill。"
---

# Crater 开发 · 发布

**开始前先应用 [`crater-devel-shared`](../crater-devel-shared/SKILL.md)。** 本 Skill 负责开发者侧的发布准备与执行流程，也覆盖 `charts/` 和 `grafana-dashboards/` 开发。只更新公告文案时完成相关准备步骤即可，不自动开始发布。

## 先读权威规范

按任务读取以下章节；版本规则、文案要求与发布约束以这些文档为准，不在 Skill 中另立标准。

| 范围 | 规范入口 |
|------|----------|
| 正式发布、tag、Release 文案、发布状态 | 根 `CONTRIBUTING.md` → Publish Workflows、Release Preparation And Verification、Release Notes、Application Build Versions |
| What's New 内容、版本与验证 | `frontend/CONTRIBUTING.md` → What's New；实现时同时加载 `crater-devel-code` |
| CLI 暂存、管理员审批与安装验证 | `cli/CONTRIBUTING.md` → Release Maintenance、Staged npm publication |
| Chart 版本、配置、README 与验证 | `charts/CONTRIBUTING.md`、`charts/crater/README.md` |
| 文档整理与 PR 审查 | `crater-devel-docs`、`crater-devel-review` |

**边界**：把 Crater 部署 / rollout 到具体（生产 / 内部）集群、`kubectl` 重启、核对 GHCR 镜像 digest、`act-gpu-cluster` 等**集群运维**面向集群管理员，**不属于本 Skill 也不属于 `crater-devel-*` 这套开发者 Skill**；那类任务用面向管理员的 `crater-rollout` Skill。

## Chart 开发

修改 Chart 模板、依赖、配置逻辑或配置项行为 / 默认值时，按 Chart 贡献规范联动 values、模板、README 和英文注释，并执行对应验证。开发 PR 保持 `version` / `appVersion` 不变，版本检查只校验合法性与一致性。values 等配置改动先累计，由维护团队在正式发布准备时统一升版、发布。开发者须先与维护团队沟通并确认发布版本方案，Agent 不得因日常 Chart 修改自行升版。文档引用版本遵循 `website/CONTRIBUTING.md` 的占位约定。对照真实配置时遵守根文档的敏感信息边界。Chart 仅由精确 `vX.Y.Z` tag 触发 CI 发布，两个版本字段必须等于 tag 版本；main、手动 dispatch 和 GitHub Release 均不触发发布。通常无需本地手动打包或推送。

涉及配置兼容时，按根 CONTRIBUTING 的「Image Compatibility With Released Charts」及 Chart 贡献规范，以当前已发布正式 Chart 的 values、渲染配置和部署清单核对新镜像；需要代码验证时使用 code Skill。记录缺少新配置时的启动、已有功能与新功能行为，不把工作树 Chart 的渲染成功视为旧 Chart 兼容证据。发布准备中汇总已与维护团队确认的兼容性例外，先核对开发 PR 已说明是否支持当前正式版本配置，不兼容时已解释设计目标、取舍与选择理由，再将团队确认的决定、受影响版本及 values / Chart / 迁移步骤带入管理员发布说明；缺少确认时报告待确认，不自行认定例外已获接受。

## 正式发布流程

1. **确定范围与版本**：确认上一个正式版本、预期发布组件，以及用户授权的是文案准备还是实际发布。按根与 Chart 贡献规范检查上次正式发布以来的累计变化，包括前后端接口新增功能或行为变化，据此向维护团队提出版本建议，由团队确认目标版本及具体提升 patch、minor 还是 major。先核对已有沟通与确认，已有确认可直接沿用；尚未确认时保持版本字段不变，先完成范围整理并请求团队确认。此时只确定目标版本，不提前修改 Chart 发布版本。读取当前 workflow，不凭历史发布经验猜测触发器或产物。
2. **整理文案**：阅读上一版公告与本次包含的合并改动，按前端 What's New 规范起草简短引言与主题要点，交维护者核对事实和措辞，再更新组件版本与各语言文案。起草 GitHub Release 前，先读取最近一至两次已发布的正式 Release（可用 `gh release list` / `gh release view`），参考其标题、语言顺序、段落结构和完整变更链接格式。按根 Release Notes，以同一份已审阅内容为事实基础，面向集群管理员调整表述，突出实际的部署、配置、兼容性、运维及升级影响；不原样复制弹窗，不保留应用内反馈邀请，也不凭空添加管理员操作。完整变更链接使用实际存在的上一次发布与目标 tag。
3. **准备合并**：发布内容和人工检查就绪后，在最后一个发布准备提交中统一提升 Chart `version` / `appVersion`、同步 README，与目标 tag 对齐，再验证最终改动。按 shared 的实现、验证、人工检查和 PR 流程完成发布准备；用 review Skill 自检。记录需要维护者亲自查看的弹窗、语言和确认行为。只完成本次授权范围，不能把“准备发布”理解为自动合并 PR。
4. **锁定发布点**：提前确认已有授权覆盖目标版本的 tag 推送及可选 Release 发布，未覆盖时才请求补充授权。最后一个发布准备提交合入 `main` 后，核对根发布检查项与合并后的准确 SHA，展示 tag、目标 SHA、包含范围和预期产物，并立即在该提交上创建、推送匹配 tag。Squash merge 后不得使用原功能分支 SHA；升版到打 tag 之间不插入无关改动，若仍需修正则重新验证最终发布提交。只推送明确的 tag，不顺带推送本地分支。
5. **跟踪实际状态**：按目标 tag / SHA 查找各发布 workflow，分别记录成功、失败、仍运行和待审批的组件。失败时先读取 job 日志并核实已有产物；按贡献规范决定重试路径，不把重跑当作自动采用新源码的方式，不得用不同内容覆盖已有 Chart 版本；源码修复须使用新版本和新 tag。
6. **交接 npm 审批**：CLI 暂存成功后，给管理员提供 `cli/CONTRIBUTING.md` 中的 Staged Packages 网页链接、目标版本、七个预期包及 workflow 链接，指引其按该文档检查并审批。没有审批证据时明确标为“待管理员审批”，不宣称公开发布完成，也不代替管理员处理 2FA。
7. **验证并收尾**：文档中的 Chart 版本来自源码，不代表包已可用；安装前须确认对应 tag 的 Helm 发布成功，不能仅凭升版或 tag 存在宣称可用。按根文档和 CLI 文档核验公开产物、隔离安装与版本信息；如获授权创建 Release，先让维护者核对最终文案，确保它与实际可用状态一致。输出 tag / SHA、workflow / Release 链接、产物和测试结果、待办项；发布与集群部署分开交接。
