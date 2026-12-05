---
applyTo: "charts/**"
---

# Helm Chart 开发与审查规范

此文档针对 `charts/` 目录下的 Helm Chart 配置及相关文档变更提供**审查指引**。

**完整开发规范以 [`charts/CONTRIBUTING.md`](../../charts/CONTRIBUTING.md) 为权威来源**（版本管理、配置文档、注释、安全与验证）；本文档不重复其全部内容，仅固化最重要的拦截项与审查特有补充。

## 核心规范 (Core Requirements)

以下为高优先拦截项（完整规则见 `charts/CONTRIBUTING.md`）：

- **版本同步**: `charts/crater/Chart.yaml` 中的 `version` 与 `appVersion` 必须是相同的三段式语义化版本。开发 PR 保持共享发布版本不变，模板、依赖和配置变动累计到维护团队统一发布，但配置文档仍须同步。
- **版本级别与时机**: 正式发版准备时，根据上次正式发布以来的累计变化统一提升版本，包括前后端接口新增功能或行为变化；共享发布版本由维护团队统一管理，具体提升 patch、minor 还是 major，由维护团队根据实际改动决定；开发者须先与维护团队沟通并确认发布版本方案，不得自行修改版本字段。CLI / 后端 API 兼容版本按根规范随契约变化独立维护。
- **GitHub tag**: Helm 仅由精确 `vX.Y.Z` tag 发布，版本必须与 `version` / `appVersion` 一致；不允许 main、手动 dispatch 或 GitHub Release 触发发布。版本统一在最后一个发布准备提交中提升；合入 main 并确认合并后 SHA 后，立即在该提交创建、推送对应 tag，不得移动已发布 tag 或用不同内容覆盖已有版本。
- **镜像配置兼容**: 按 Chart 贡献规范检查新镜像对当前已发布正式 Chart 的 values、渲染配置和部署清单的兼容性，覆盖启动、已有功能和新字段缺失行为。每个开发 PR 须说明当前正式版本配置兼容性；不兼容时说明设计目标、取舍与选择理由，经维护团队确认后补充升级影响和步骤；仅在开发 Chart 增加默认值不能证明兼容。
- **配置文档同步**: 修改 `values.yaml` 参数后，必须同步更新 `charts/crater/README.md`；新增配置参数须包含含义描述、默认值与必要的使用说明 / 示例。
- **注释规范**: `values.yaml` 新增配置项必须包含准确、清晰、能辅助用户理解用途与期望值的**英文注释**。
- **安全**: 严禁提交真实密钥、Token、密码、证书、kubeconfig、内部专用 endpoint 或生产凭据。

## 优化建议 (Optimization Suggestions)

文档自动化（`helm-docs`）、配置命名、注释清晰度、resource requests / limits、安全敏感默认值与模板稳健性等建议，详见 `charts/CONTRIBUTING.md`；审查时据此提出 SHOULD 级建议。
