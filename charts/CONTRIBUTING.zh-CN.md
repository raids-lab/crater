[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# 为 Crater Helm Charts 贡献

本文档覆盖 `charts/`，尤其是 `charts/crater` Helm Chart。请先阅读仓库根 [CONTRIBUTING](../docs/zh-CN/CONTRIBUTING.md)，了解全仓库流程、分支规则、PR 要求和跨模块约束。

修改 Chart 元数据、`values.yaml`、Helm 模板、依赖、生成的 Chart README 或发布版本时，使用本文档。

## Chart 文件

- `charts/crater/Chart.yaml`：Chart 元数据与发布版本字段。
- `charts/crater/values.yaml`：面向用户的 Chart 配置。
- `charts/crater/templates/`：Helm 渲染出的 Kubernetes manifests。
- `charts/crater/README.md`：由 Chart 元数据与 values 生成的参数文档。

## 改动流程

1. **判断是否影响用户配置**。新增、删除、重命名配置项，或改变配置项行为 / 默认值，都视为配置变更。
2. **同步修改 Chart 与文档**。修改 `values.yaml` 参数后，必须同步反映到 `charts/crater/README.md`。
3. **累计改动，在发布准备时统一升版**。开发 PR 保持共享发布版本不变，模板、依赖和配置改动累计到维护团队统一发布；`version` 与 `appVersion` 保持相同。
4. **验证渲染与文档**。PR 通过 `.github/workflows/helm-chart-validate.yml` 执行 lint、模板渲染、版本格式与一致性检查、校验器测试和打包 smoke test。精确的 `vX.Y.Z` tag 触发 `.github/workflows/helm-chart-publish.yml`，检查 `version` 与 `appVersion` 和 tag 一致后发布到 GHCR OCI。

## 版本管理

`charts/crater/Chart.yaml` 使用一套共享发布版本，`version` 与 `appVersion` 保持相同。版本由维护团队统一管理和提升；开发者须先与维护团队沟通并确认发布版本方案，再修改这两个字段，不得自行升版。

- 开发 PR 保持两个版本字段不变。模板、依赖、values 等配置改动先在仓库中累计，平台侧不逐次发布新的 Helm 包；开发时同步更新 `charts/crater/README.md`，由维护团队在正式发布准备时统一升版。
- 两个字段必须使用相同的三段式 `X.Y.Z` 语义化版本，不含前导零、预发布后缀或构建元数据。
- 累计发布内容仅包含兼容的 `values.yaml` 变更时，可提升 patch；破坏性配置变更须按实际影响选择版本级别。
- 正式发版准备时，根据上次正式发布以来的累计变化提升版本号，包括前后端接口新增功能或行为变化。具体提升 patch、minor 还是 major，由维护团队根据实际改动决定。
- 在最后一个发布准备提交中统一升版并同步 README。合入 `main` 后确认合并后的 SHA，立即在该提交上创建并推送匹配的 `v<version>` tag。
- 每次发布选择尚未使用的新版本。已发布 tag 固定指向原提交，源码修复使用新的版本和 tag。
- 管理员使用所在环境的 values 和镜像 tag 部署 Chart。

CLI / 后端 API 兼容版本随 API 契约变化独立维护，具体遵循根贡献文档的 [CLI / 后端 API 兼容版本](../docs/zh-CN/CONTRIBUTING.md#cli--后端-api-兼容版本) 规则。

## 与新镜像的兼容

遵循根文档的[镜像配置兼容规则](../docs/zh-CN/CONTRIBUTING.md#镜像与正式-chart-的配置兼容)：新镜像默认应兼容当前已发布的正式 Chart 及其支持的配置。

- 修改配置时，对照正式 Chart 的 values、渲染后的配置与部署清单，验证受影响的启动路径、已有功能和缺少新字段时的行为。
- 通过应用默认值或按需启用方式处理缺少新配置的情况；仅在开发中的 Chart 增加默认值，无法覆盖正式 Chart。
- 每个开发 PR 都须说明是否支持当前正式版本的配置文件，注明基线和依据。不兼容时，先说明设计目标、取舍和为什么选择不保留兼容，与维护团队沟通确认，再补充受影响的版本与功能、升级步骤及团队确认结果。同步 Chart README 和相关管理员文档，并将升级指引纳入发布说明。

## Values 与文档

- 新增配置参数必须包含清晰的含义描述、默认值，以及必要时的使用说明 / 示例。
- `values.yaml` 中新增配置项必须包含准确、清晰、能帮助用户理解用途与期望值的英文注释。
- 推荐通过 `helm-docs` 维护 `charts/crater/README.md`。
- 不得让生成的 Chart 文档与 `Chart.yaml` 或 `values.yaml` 漂移。

## 质量与安全

- 配置项命名保持语义化，并与既有命名风格一致。
- 模板应简洁、稳健、可读；当 Helm helpers / pipelines 能让渲染结果更安全或更清晰时，优先使用。
- 关注资源 requests / limits、安全敏感默认值，以及与 Chart 已管理 Kubernetes 对象的兼容性。
- 严禁提交真实密钥、Token、密码、证书、kubeconfig、内部专用 endpoint 或生产凭据。
- 示例中的占位密钥必须明显是假的，例如 `<MUSTEDIT>` 或 `<MASKED>`。

## 提交 Chart 改动前

- PR 改动 `charts/**` 或任一 Helm workflow 时自动运行 **Validate Helm Chart**。只有匹配的精确 `vX.Y.Z` tag 会触发 **Publish Helm Chart**，验证、打包并推送 Chart 到 `oci://ghcr.io/raids-lab/crater`。
- 本地安装 Helm 后，运行 `make -C charts pre-commit-check` 检查工作树。根 pre-commit hook 在暂存 `charts/**` 变更时执行同一命令；两个 Helm workflow 也复用此入口。
- `make -C charts lint` 检查版本格式与一致性并执行 `helm lint`；`make -C charts test` 执行校验器回归测试、模板渲染和临时目录打包测试，结束后清理临时产物.
- 若运行了本地检查，在 PR 描述中写清具体命令与结果。
- 任一版本字段变化时，确认 `version` 与 `appVersion` 完全相同。
- 确认 `charts/crater/README.md` 已反映 `values.yaml` 变更。
