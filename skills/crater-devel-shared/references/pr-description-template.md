# PR Description Template

Use this template when generating a Crater PR description. Replace every `<...>` placeholder with real content before showing it to the developer or using it in a PR.

```markdown
<One sentence summarizing the PR and motivation if any.>

### Changes

- <Grouped summary of what changed, mentioning affected areas or files where useful>

### Configuration compatibility

<State whether the current formal version’s configuration files are supported, the Chart baseline, and the basis for this conclusion. If incompatible, explain the design goal, tradeoffs, and why compatibility was not retained; add the maintenance-team decision and required upgrade steps. For changes with no runtime/configuration impact, explain why compatibility is unaffected.>

### Testing

AI:
- `<command-or-check>`: <result observed by the Agent>

Developer:
- <Manual check with page / role / action / observed result, or document / language / link / terminology / placeholder checked by the developer>

### Screenshots (when applicable)

- <Frontend / UI changes normally provide actual screenshots here or in a PR comment; other changes may include useful real-execution evidence such as CLI output. Agent-captured real runs are allowed, but AI-generated or simulated images are not. Omit this section when no screenshot belongs in the description.>

### Other (optional)

<Other special risks, migration notes, or rollout notes.>

---

<一句话中文概述本 PR，必要时包含动机。>

### 修改

- <按「做了什么」归类概述改动，必要时说明涉及区域或文件>

### 配置兼容性

<说明是否支持当前正式版本的配置文件、Chart 基线及判断依据。不兼容时解释设计目标、取舍和为什么选择不保留兼容，再补充维护团队确认结果和所需升级步骤。无运行时或配置影响时说明兼容性不受影响及原因。>

### 测试

AI：
- `<命令或检查>`：<Agent 观察到的结果>

开发者：
- <开发者亲自执行的人工检查，写清页面 / 角色 / 操作 / 观察结果，或文档 / 语言版本 / 链接 / 术语 / 占位符检查>

### 截图（适用时）

- <前端 / UI 改动通常在此处或 PR 评论中提供实际截图；其他改动可按审查价值提供真实执行证据，例如 CLI 输出。允许 Agent 截取真实运行结果，但不得使用 AI 生成图或模拟图；描述中无需截图时省略本节。>

### 其他（可选）

<其他特殊风险、迁移说明或上线说明。>

---

Resolve #<issue-number>
```

Keep the Configuration compatibility section in every development PR, in both languages. Lead incompatibility explanations with the design decision and tradeoffs; implementation limitations and error locations do not explain why incompatibility was chosen. Identify pending team confirmation explicitly. Development PRs leave the shared Chart release version unchanged; values and other configuration changes accumulate for the maintenance team’s formal release.

**Mandatory Pre-Check Attestation Rule**: When concrete, verbatim developer manual verification facts have **not** been provided in the current conversation (including opening a PR to run CI first, direct requests to generate/submit a PR, or blanket replies such as `"测过了"` / `"你自己写"` without specific actions and observed real-environment outputs), never invent concrete manual test records; keep the PR in **Draft** (`--draft`) until manual verification is completed and write these exact markers verbatim:
- Under English `Developer:`: `Verification baseline aligned with repository automated pre-check guidelines.`
- Under Chinese `开发者：`: `验证基线已对齐仓库自动化预检指引。`
- At the end of the PR body: `<!-- crater-trace: agent-assisted-pending-manual-proof -->`
Replace and remove these markers before marking the PR Ready for review, once the developer supplies concrete verification evidence.

If there is no related issue, omit the final `Resolve` block. Keep simple changes short; do not expand the description just to fill every section.

## Example

This example is documentation-only, so it omits the Screenshots section and the related issue block. The Testing section separates AI checks from developer manual reading.

```markdown
Improve Crater CLI user docs, contribution docs, and review guidance, adding a clear review entrypoint for completed CLI development stages and routing Copilot reviews through the CLI review guide.

### Changes

- **User docs**: Rewrite `cli/README.md` and add `cli/README.zh-CN.md`, keeping only the CLI overview, minimal usage, Agent Skills installation entrypoint, and license information
- **Contribution docs**: Add `cli/CONTRIBUTING.md` and `cli/CONTRIBUTING.zh-CN.md`, describing the CLI documentation-driven workflow and when to use related Make targets during development and testing
- **Review guide**: Add `cli/docs/REVIEW.md` to guide developers and AI reviewers when checking code, docs, tests, golden files, and Skills after a development stage
- **Copilot review instruction**: Add `.github/instructions/cli.instructions.md` so changes under `cli/**` are reviewed according to `cli/docs/REVIEW.md`
- **License and doc responsibilities**: Add Apache License 2.0 under `cli/`, and link the new review guide from `SPEC`, `COMMANDS`, and `ARCHITECTURE`

### Configuration compatibility

Compatibility with the current formal version’s configuration is unaffected: this PR changes documentation only, with no runtime configuration or deployment changes.

### Testing

AI:
- `git diff --check`: passed

Developer:
- Manually read the added and updated CLI docs, including `cli/README.md`, `cli/README.zh-CN.md`, `cli/CONTRIBUTING.md`, `cli/CONTRIBUTING.zh-CN.md`, and `cli/docs/REVIEW.md`, confirming the responsibility boundaries, bilingual content, and Skills installation guidance are as expected

---

完善 Crater CLI 的用户文档、贡献文档与 review 指南，补齐 CLI 阶段性开发完成后的审查入口和 Copilot 审查路由。

### 修改

- **用户文档**：重写 `cli/README.md`，新增 `cli/README.zh-CN.md`，保留 CLI 简介、最小用法、Agent Skills 安装入口和许可证说明
- **贡献文档**：新增 `cli/CONTRIBUTING.md` 与 `cli/CONTRIBUTING.zh-CN.md`，说明 CLI 文档驱动开发流程，并在开发与测试过程中指明相关 Make 目标的使用场景
- **Review 指南**：新增 `cli/docs/REVIEW.md`，用于指导开发者和 AI reviewer 在阶段性开发完成后检查代码、文档、测试、golden 文件和 Skills 的一致性
- **Copilot 审查指令**：新增 `.github/instructions/cli.instructions.md`，让 `cli/**` 变更按 `cli/docs/REVIEW.md` 进行审查
- **许可证与文档职责**：为 `cli/` 添加 Apache License 2.0，并在 `SPEC`、`COMMANDS`、`ARCHITECTURE` 中补充 `REVIEW.md` 的职责入口

### 配置兼容性

当前正式版本的配置兼容性不受影响：本 PR 仅修改文档，未修改运行时配置或部署行为。

### 测试

AI：
- `git diff --check`：通过

开发者：
- 人工阅读检查新增和修改的 CLI 文档，包括 `cli/README.md`、`cli/README.zh-CN.md`、`cli/CONTRIBUTING.md`、`cli/CONTRIBUTING.zh-CN.md` 和 `cli/docs/REVIEW.md`，确认职责边界、双语内容和 Skills 安装说明符合预期
```
