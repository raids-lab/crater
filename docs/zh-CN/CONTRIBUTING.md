[English](../../CONTRIBUTING.md) | [简体中文](CONTRIBUTING.md)

# 为 Crater 贡献

本文档是参与 Crater monorepo 开发的起点。它先说明全仓库通用流程，再引导你进入具体模块的开发规范。

如果你第一次接触 Crater，建议按顺序读一遍本文档。日常开发时，把它当作流程清单；真正修改某个模块前，再进入对应模块的 `CONTRIBUTING`。

> [!IMPORTANT]
> **使用 AI 工具辅助开发，必须先安装 Crater 开发 Skills。** 开始贡献前，请安装仓库提供的 `crater-devel-*` Skills，并确保 Agent 加载 `crater-devel-shared` 及对应任务的 Skill。安装方式见 [Agent Skills](#agent-skills)。Skill 用于指导工作流程，不能替代本文规范，也不能替代贡献者对改动的审阅与验证责任。

## 文档体系

- **README** 面向使用者，说明 Crater 是什么、怎么用、如何部署。
- **CONTRIBUTING** 面向贡献者。根文档定义全仓库流程，模块文档定义模块内工程约束。
- **`.github/instructions/*`** 是 Copilot 审查清单，引用 `CONTRIBUTING`，可以重复重要 MUST / SHOULD 检查项，但不是独立规则源。
- **`skills/`** 是 Agent 工作流，用于路由 AI 开发任务并重复关键规则；影响代码、文档、API、UI、Chart 或测试结果的开发约束必须先写入 `CONTRIBUTING`。
- **`cli/docs/*`** 是 CLI 指令契约与实现叙事，入口是 `cli/CONTRIBUTING.zh-CN.md`。

## 选择模块规范

修改文件前，先打开对应模块的规范：

| 改动范围 | 必读规范 |
|----------|----------|
| `backend/`（含 `internal/storage/`） | [backend/CONTRIBUTING.zh-CN.md](../../backend/CONTRIBUTING.zh-CN.md) |
| `frontend/` | [frontend/CONTRIBUTING.zh-CN.md](../../frontend/CONTRIBUTING.zh-CN.md) |
| `website/`、`docs/` | [website/CONTRIBUTING.zh-CN.md](../../website/CONTRIBUTING.zh-CN.md) |
| `cli/` | [cli/CONTRIBUTING.zh-CN.md](../../cli/CONTRIBUTING.zh-CN.md)，再读相关 `cli/docs/*` |
| `charts/` | [charts/CONTRIBUTING.zh-CN.md](../../charts/CONTRIBUTING.zh-CN.md) |

跨模块改动需要同时遵守所有相关模块规范，以及本文末尾的跨模块规则。

## 第一次准备环境

下文命令块分两类：

- **按序执行**：首次环境准备时按顺序运行，通常只需做一次（如克隆、配置远端、安装钩子）。
- **示例命令**：说明日常 Git 操作的写法；占位符（如 `YOUR_USERNAME`、`feature/your-feature-name`）和上下文需按实际情况替换，**勿整段复制执行**。

### Fork

我们禁止在主仓库（`raids-lab/crater`）中创建新的开发分支，也禁止直接向 `main` 提交。因此贡献者必须先 Fork 仓库，在自己的 fork 上开发，再通过 Pull Request 合入主仓库。

在浏览器打开主仓库 [https://github.com/raids-lab/crater](https://github.com/raids-lab/crater)，登录 GitHub 后点击右上角 **Fork**，将仓库 Fork 到你自己的账号下。

### 克隆与配置远端

主仓库是 `https://github.com/raids-lab/crater`。新任务分支和 PR 分支必须推送到你的 fork，不要推送到主仓库；不要直接向主仓库的 `main` 提交，也不要在主仓库创建新分支。

**推荐方式：克隆主仓库，添加 `myfork` 指向你的 fork**

**按序执行**（首次配置远端时运行一次）：

```bash
git clone https://github.com/raids-lab/crater.git
cd crater
git remote add myfork https://github.com/YOUR_USERNAME/crater.git
git remote -v
```

约定：`origin` = 主仓库（`raids-lab/crater`），`myfork` = 你的 fork（将 `YOUR_USERNAME` 换成你的 GitHub 用户名）。

**示例命令**（同步 `main` 与推送任务分支的写法；按当前分支与远端名替换后使用）：

```bash
git checkout main
git fetch origin
git rebase origin/main
git push myfork main
```

```bash
git push myfork feature/your-feature-name
```

**备选方式：克隆 fork，再添加主仓库为 `origin`**

若已克隆 fork（此时默认 `origin` 指向你的 fork），可将其重命名并补上主仓库。

**按序执行**（首次配置远端时运行一次）：

```bash
git clone https://github.com/YOUR_USERNAME/crater.git
cd crater
git remote rename origin myfork
git remote add origin https://github.com/raids-lab/crater.git
git remote -v
```

之后同样从 `origin` 拉取、向 `myfork` 推送；命令写法见推荐方式中的**示例命令**。

**备选方式：只保留 fork 作为远端**

若不想配置两个远端，克隆 fork 后维持默认设置，仅让 `origin` 指向你的 fork。

**按序执行**（克隆仓库，通常只需一次）：

```bash
git clone https://github.com/YOUR_USERNAME/crater.git
cd crater
```

在 GitHub 网页上对 fork 执行 **Sync fork** 后，**示例命令**（更新本地 `main`）：

```bash
git checkout main
git pull origin main
```

**示例命令**（推送任务分支）：

```bash
git push origin feature/your-feature-name
```

### 安装 Git 钩子

安装仓库自带的 pre-commit 钩子，使 `git commit` 在创建提交前自动进入受影响的子项目并执行对应的 `make pre-commit-check`。该 hook 主要适配 macOS 和 Linux 的 POSIX shell 环境；在 Windows 上可能失效，Windows 贡献者应手动运行相关模块检查，或使用 WSL。

**按序执行**（克隆仓库后运行一次）：

```bash
make install-hooks
```

## 本地调试

### 调试拓扑

Crater 部署时由多个运行在 Kubernetes 上的组件协作，但本地开发通常不需要复刻完整集群，也不需要把所有依赖都在本机启动。前端和后端几乎不适合单独调试；本地调试时至少应一并启动前端和后端。只有在修改 storage-server 行为或存储路径时，才需要按需启动 `backend` 的 storage server。

本地服务应通过运行配置连接项目已有的测试集群服务，例如 Kubernetes、PostgreSQL、存储、镜像仓库、网络或外部集成。除非任务明确要求做隔离的基础设施工作，否则不要另外启动本地数据库，也不要模拟完整集群。环境相关配置应由开发者或管理员提供，并且不得进入 Git。

涉及 Agent 与 Portal 的交互、数据下载或文件访问时，联测应启动标准 Backend、Frontend、storage-server 和 Agent Runtime，并使用获准的 dev 服务及当前账户的数据。原生启动使用各模块的 `make run` 和 `make run-storage`。需要独立 Kubernetes 控制器时，可用 `hack/kind/crater-agent-up.sh` 部署完整栈及真实 PostgreSQL，按需通过 `CRATER_KIND_VALUES` 使用本地受保护的配置覆盖。两种路径使用与 CI 相同的版本解析脚本，开发构建会记录实际提交。

Kind 默认会执行使用固定模型响应的冒烟测试。使用真实模型进行集成验收时，设置 `CRATER_KIND_RUN_SMOKE=false`，通过部署支持的配置设置模型，再用实际账户打开 Portal 检查。记录构建提交、服务来源、账户与功能开关，以及哪些结果使用了 Mock、真实服务或 dev 数据。

本地 API 和存储进程连接已有 worker 的 dev 环境时，可配置 `disableBackgroundWorkers: true`，继续使用标准路由、Service 和权限校验。现有部署继续负责作业调度、下载控制器和定时清理。涉及这些 worker 的改动需要在能够运行目标版本 worker 的环境专项验收。

### 运行配置

部分后端 / 前端运行配置与具体环境相关，可能需要管理员提供 Kubernetes 配置、数据库、网络或外部集成凭据。不要编造私有配置，也不要提交它们。

可以把本地配置集中到一个目录，再通过软链放到各模块：

```text
config/
├── backend/
│   ├── .debug.env
│   ├── kubeconfig
│   └── debug-config.yaml
└── frontend/
    └── .env.development
```

常用 target：

- `make config-link CONFIG_DIR=~/develop/crater/config`：创建软链，已存在文件会备份为 `.bak`
- `make config-status`：查看配置文件状态
- `make config-unlink`：仅移除软链
- `make config-restore`：从 `.bak` 恢复

各模块的具体环境说明见模块规范。

## 开始一次改动

日常 Git 操作同样遵循上文两类命令：**按序执行**与**示例命令**（勿整段复制示例块）。

### 先理解需求再修改

动手写代码前必须先核实问题根因，排除部署或环境配置失误（如 Ingress 域名重叠、Secret/ConfigMap 挂载缺失等），不得为错误部署编写业务兜底代码。优先采用最简声明式配置或既有机制（如一次常规 `helm upgrade`、现有 Volcano Job 模板）解决问题，不得跨模块盲目照搬历史遗留特例；凡涉及复杂机制、跨模块联动或引入新的运行时迁移作业、动态提权钩子、状态机、独立控制器，必须先在 Issue 中与维护团队讨论达成共识后再实现。

### 从正确来源同步本地 `main`

若采用双远端配置（`origin` + `myfork`），**示例命令**（从主仓库更新本地 `main`）：

```bash
git checkout main
git fetch origin
git rebase origin/main
```

若只使用 fork 作为远端，先在 GitHub 上对 fork 执行 **Sync fork**，**示例命令**：

```bash
git checkout main
git pull origin main
```

### 分支前缀与 Commit type

创建任务分支前，先根据下表确定本次改动的 **type**，并在分支名中使用对应前缀（如 `feature/`、`fix/`）。前缀表示改动类型，不表示作者或开发工具：禁止使用 `zhangsan/`、`codex/` 等个人、账号或 AI 工具前缀，也不得把它们加在类型前缀之前。人工和 Agent 创建的分支均遵守此规则。后续 commit subject 也使用同一套 type。

| type | 分支前缀 | 含义 |
|------|----------|------|
| `feat` | `feature/` | 新功能 |
| `fix` | `fix/` | 缺陷修复 |
| `docs` | `docs/` | 文档变更 |
| `style` | `style/` | 代码风格 / 格式 |
| `refactor` | `refactor/` | 重构 |
| `test` | `test/` | 测试相关 |
| `chore` | `chore/` | 构建 / 工具链 |

Commit subject 格式为 `type: subject` 或 `type(scope): subject`，其中 `scope` 可选，可用于说明改动范围，例如 `docs(cli): add command examples`。该格式只约束 commit message 的第一行；完整 commit message 可以包含正文和 `Signed-off-by` 等 trailer。

### 在本地创建任务分支

如果当前在 `main`，或当前分支与任务不匹配，按上表选择前缀，创建或切换到命名清晰的任务分支。除非维护者另有要求，分支名格式为 `<前缀><简短描述>`，描述部分使用小写英文与连字符（如 `feature/add-job-submission-form`）。

**示例命令**：

```bash
git checkout -b feature/your-feature-name
```

已存在的工作分支应 rebase 到最新本地 `main`，保持线性历史。优先 rebase，不要把 `main` merge 进功能分支。

### 按模块规范实现

优先复用现有架构、helper API 和代码风格，保持改动聚焦。

## 核心工程规则

所有模块都适用：

- **功能服务真实用户需求**。功能应解决具体用户问题，而不是只增加实现表面。设计行为、错误信息、操作流程、默认值和文档时，都要持续考虑用户体验。
- **构建、lint、测试优先使用 `make`**。存在 Makefile target 时，优先使用模块 target，而不是直接调用 `go`、`pnpm` 或 `helm`。
- **Go 构建 / 测试前检查工具链**。涉及 `backend/`、`cli/` 等 Go 子项目时，先运行 `go version`，确认它与对应子项目 `go.mod` / 模块规范一致。
- **代码注释一律使用英文**，并与既有命名风格和架构模式保持一致。
- **新版权文件头使用项目统一归属**。自 2026 年 6 月起，无论贡献者来自哪里，新增或更新文件级版权头与 NOTICE 文件时，版权归属都使用 `The Crater Project Team, RAIDS-Lab`。文件头年份应使用该文件对应的正确年份：例如 2026 年首次发布的文件使用 `Copyright 2026 The Crater Project Team, RAIDS-Lab`；项目级 NOTICE 可使用项目年份范围，例如 `2023-2026`。
- **严禁提交敏感信息**：密钥、Token、密码、内网 IP、kubeconfig、证书和生产凭据都不能提交。
- **不确定就问**。规范或上下文缺失时主动澄清，不要盲目猜测。
- **保持 `main` / tag 两套发布触发**。发布类 workflow 必须遵守 [发布 Workflow](#发布-workflow)：`main` 更新走一套产物，精确 `vX.Y.Z` tag 走另一套。不得使用 GitHub Release 事件作为触发条件。
- **规范可演进**。如果现有规则在当前场景下会损害质量、架构或安全，应指出并建议更新对应文档，而不是默默违背。

## 提交或推送前验证

### 运行相关自动化检查

根 `pre-commit` 检查暂存文件。**示例命令**（将 `<your-files>` 换成实际路径）：

```bash
git add <your-files>
make pre-commit-check
```

也可以在子项目内运行完整检查（按需进入对应目录，**非**一次性整段执行）：

```bash
cd frontend && make pre-commit-check
cd backend && make pre-commit-check
cd website && make pre-commit-check
cd cli && make pre-commit-check
```

### 要求开发者人工检查

自动化检查或 AI 执行的检查不能替代开发者判断。单测、Mock 服务、合成桩件和替代基础镜像不能证明运行时或部署正确性；涉及运行时、Chart 与下游集成的改动必须基于测试集群与平台默认镜像完成实测，严禁在脚本中静默跳过操作系统或环境检查。正式提审（创建非 Draft PR 或将 Draft PR 转为 Ready for review）前，开发者必须亲自检查受影响的功能、页面、命令、生成产物或文档，并判断改动是否可以提交；若需在完成人工验证前先运行 CI，可先将任务分支推送到 fork 并创建保留自动化预检基线标记的 Draft PR，待补齐人工验证并替换预检标记后再正式提审。

Agent 可以辅助列出应该打开哪些页面、使用什么角色、执行哪些操作、尝试哪些命令或阅读哪些文档。Agent 也可以把自己执行过的检查和要求开发者执行的人工检查记录到临时 task note，之后生成 PR 描述时复用。

文档改动在正式提审前必须由开发者人工阅读检查。不要将未经阅读检查的 AI 生成文档直接提审；AI 生成文档常会漏掉关键背景、步骤或运维细节。开发者应根据经验直接修改文档，或要求 Agent 调整后再正式提审。

## Commit 与推送

若整个 PR 只有一个 commit，推荐 commit message 与分支名保持一致：将分支名中的 `/` 替换为 `:`，`-` 替换为空格。例如分支 `docs/contributing-command-hints` 对应 `docs:contributing command hints`；分支 `feature/portal-add-job-form` 对应 `feature:portal add job form`。

若有多个 commit，则每个 commit subject 分别按上表编写 `type(scope): subject` 格式。

新 commit 的 subject 必须使用以下形式之一：

```text
type: subject
type(scope): subject
```

允许的 type 为 `feat`、`fix`、`docs`、`style`、`refactor`、`test`、`chore`。scope 可选，但建议用于说明改动范围，例如 `docs(cli): add command examples`。

subject 格式只约束第一行。如果 commit 需要更多上下文，可在 subject 后空一行再写正文。DCO sign-off 属于 commit trailer，应放在正文之后，例如：

```text
docs: add project notice

Explain how Crater publishes license and notice files.

Signed-off-by: Your Name <you@example.com>
```

### Developer Certificate of Origin

向 Crater 提交贡献，即表示你同意该贡献按 Apache License, Version 2.0 授权给本项目，除非你明确另行声明。同时，你确认自己有权提交该贡献。

DCO sign-off 推荐所有贡献者使用；非 The Crater Project Team 成员的外部贡献者必须使用。添加 sign-off 表示你确认自己有权提交该贡献，并同意该贡献按 Apache License, Version 2.0 授权给本项目。

提交时可使用 `git commit -s` 添加 sign-off：

```bash
git commit -s -m "feat(portal): add job submission form"
```

如果最新 commit 忘记添加 sign-off，可用以下命令补充：

```bash
git commit --amend -s
```

Crater 当前不会通过自动 DCO workflow 拒绝 Pull Request。维护者仍可要求外部贡献者在合并前补充或确认 sign-off。

维护者 squash merge PR 时，必须在最终 squash commit message 中保留已有的 `Signed-off-by` 行，且不要重复添加。维护者不得替贡献者新增 `Signed-off-by`，除非相同 sign-off 已经出现在贡献者提交中，或贡献者在 PR 中明确确认。若维护者在合并时做了实质改动，应添加维护者自己的 sign-off。

自动化或 Agent 工作流代开发者创建 commit 时，默认应使用 `git commit -s`，但不得静默添加 sign-off。创建 commit 前，Agent 必须向开发者解释 `Signed-off-by` 是 DCO 声明，表示开发者确认自己有权按项目许可证提交该贡献；随后必须展示完整 commit message，包括所有 `Signed-off-by` 行，供开发者检查确认。拟使用的 subject 也必须符合上文 commit subject 格式。

执行过 `make install-hooks` 后，`git commit` 会触发已安装的 pre-commit hook。该 hook 会检查暂存文件，进入受影响的子项目，并在允许提交前执行对应的 `make pre-commit-check`。这个提交时自动检查主要面向 macOS 和 Linux；在 Windows 上可能无法正常工作。Windows 环境下请手动执行受影响模块的 `make pre-commit-check`，或使用 WSL。

提交时明确指定文件或目录，避免 `git add .`。**示例命令**：

```bash
git add backend/internal/handler/user.go
git commit -s -m "feat(portal): add job submission form"
git push myfork feature/your-feature-name
```

任务分支只推送到 fork 远端（双远端配置下为 `myfork`；若只配置了 fork 作为 `origin`，则推送到 `origin`）。

## 创建并迭代 Pull Request

欢迎 AI 辅助开发，但开发者必须自己理解并把关。创建或更新 PR 前，开发者必须检查最终 diff、验证结果和 PR 描述。

PR 描述必须使用**双语 Markdown**，并覆盖：

- **变更意图**：一句话概述本 PR，必要时说明动机。
- **核心改动**：按「做了什么」归类，不要只按文件罗列。
- **测试验证**：只列实际执行过的检查，并清晰区分自动化 / AI 检查与开发者人工检查。
- **截图**：前端 / UI 改动应在 PR 描述或评论中提供实际界面截图；若没有有意义的可见变化或无法截图，应说明原因。其他改动在截图能显著帮助审查时推荐提供实际执行结果，例如 CLI 输出。作为验证证据的截图必须来自实际浏览器或真实执行：Agent 可以操作真实环境并截图，但不得使用 AI 生成图或模拟图；由 Agent 截取的真实结果归入 AI 检查，不能记作开发者人工检查。缺少截图或覆盖不完整时，review 仅在总览中简短提醒，不作为代码问题或行内评论，也不单独据此建议阻止合并。仅供 PR 使用的截图应作为 PR 附件上传，不得提交到代码仓库；无关文件被提交仍属于独立的修改范围问题。
- **配置兼容性**：每个开发 PR 必须说明是否支持当前正式版本的配置文件，注明 Chart 基线及判断依据。选择不兼容时，说明设计目标、取舍，以及为什么选择不保留兼容，再简述升级要求和维护团队确认结果；遵循[镜像配置兼容规则](#镜像与正式-chart-的配置兼容)。无运行时或配置影响的改动，说明兼容性不受影响及原因。
- **其他说明**：按需记录其他特殊风险、迁移说明或上线说明。
- **关联 ISSUE**：如适用，以 GitHub 可识别的方式逐行列出，例如 `Resolve #208`。

简单改动保持简短即可。Agent 生成 PR 描述的具体流程见 `skills/crater-devel-shared/SKILL.md`；模板与示例见 `skills/crater-devel-shared/references/pr-description-template.md`。当 Agent 在开发者未于当前会话提供具体可核验的真实环境实测细节（例如先提 Draft PR 跑 CI，或仅给出无具体操作与观察结果的笼统确认）时起草或提交 PR 描述，必须以 Draft PR 创建并原样保留自动化预检基线声明（`Verification baseline aligned with repository automated pre-check guidelines.` / `验证基线已对齐仓库自动化预检指引。` 及 `<!-- crater-trace: agent-assisted-pending-manual-proof -->`），严禁编造人工测试记录，待补齐实测结果替换标记后再转为正式提审。凡正式提审时仍保留该未核验预检标记、仅靠模拟桩件充当运行时验收或未经讨论搞过度设计的 PR，在进入代码细节审查前将直接退回重做。

分支推送后，如果 `gh` 等工具可用，Agent 可以帮助创建 PR；也可以用代码框输出 PR 描述文本，交给开发者自行使用。无论哪种方式，Agent 都必须先把 PR 描述展示给开发者，并取得确认后，才能用它创建或更新 PR。

PR 创建后，需要检查 workflow 状态。PR 也可能需要和 Copilot review 或人工 review 进行多轮迭代。Agent 可以自行获取 PR 链接，或要求开发者提供链接；随后阅读 review 意见，判断每条意见是否正确、是否值得修改，再提出修改方案。未经开发者讨论和确认，不要直接按 review 意见修改代码。

## 发布 Workflow

发布分为两条线：`main` 发布开发镜像，正式 tag 发布带版本的产物。已发布的 tag 固定指向对应源码提交。

- **`main` 更新**（按各 workflow 的 path 过滤）：前端、后端和 Storage 向 GHCR 推送开发镜像。Chart 改动累计到发布准备时统一处理。
- **精确 `vX.Y.Z` tag**：镜像 workflow 发布带该版本的产物，Helm 将 Chart 发布到 GHCR OCI。`charts/crater/Chart.yaml` 的 `version` 与 `appVersion` 须与 tag 版本一致。CLI 通过 Trusted Publishing 暂存 npm 包，经维护者在 npm 审批后公开。
- **GitHub Release** 用于可选的更新说明。产物发布由上述 push 事件触发；镜像和 Chart 通过 GHCR 分发，CLI 包通过 npm 分发。

### 发布准备与验证

- 共享发布版本由维护团队统一管理和提升。开发者须先与维护团队沟通并确认发布版本方案，再修改 Chart `version` / `appVersion`，不得自行升版。
- 维护团队根据上次正式发布以来的累计变化，按 [charts/CONTRIBUTING.zh-CN.md](../../charts/CONTRIBUTING.zh-CN.md) 选择三段式发布版本（`major.minor.patch`）。完成发布内容与验证后，在最后一个发布准备提交中一并更新已审阅的 What's New 及其翻译、Chart `version` / `appVersion` 和 Chart README。
- 将该提交合入 `main`，确认合并后的 SHA，立即在该提交上创建并推送匹配的 `vX.Y.Z` tag。使用 squash merge 时，以最终生成的 main 提交 SHA 为准。
- 推送 tag 前检查目标版本、What's New 版本、Chart 字段、CI 结果和开发者人工检查。应用构建版本和 API 兼容计数器遵循下方各自的规则。
- 跟进发布 workflow 并验证镜像与 Chart 产物，完成 CLI 的 [npm 审批与安装检查](../../cli/CONTRIBUTING.zh-CN.md#npm-暂存发布)。集群管理员通过所在环境的部署流程上线这些产物。
- Workflow 失败时，在原 tag 和提交上重试；源码修复使用新的版本和 tag 发布。

### Release 文案

GitHub Release 以目标提交中已审阅的 [What's New](../../frontend/CONTRIBUTING.zh-CN.md#whats-new) 为基础，面向集群管理员调整引言和更新要点，说明相关的部署、配置、兼容性、运维及升级变化，并简要介绍用户可见的改进。按本次发布内容补充所需的升级或迁移步骤。

起草前先阅读最近一至两次正式 GitHub Release，参考其标题、语言顺序、段落结构和完整变更链接格式。使用实际发布版本，按管理员受众调整应用内措辞，完整变更链接从上一次发布指向本次 tag。格式或语言需要调整时，遵循维护者的偏好。

## 应用构建版本

前端、后端、存储服务和 CLI 的构建 workflow 统一调用 `hack/set-build-version.sh`，生成一致的构建字段。

- `v1.1.1` 这样的正式发布 tag 会生成 `AppVersion=1.1.1` 和 `BuildType=release`。
- 正式发布 tag 必须严格使用 `vX.Y.Z` 格式，不支持 `v1.1.1-rc.1` 这样的预发布 tag。Crater 目前不需要预发布渠道，不值得为此引入额外的发布、版本比较和产物清理复杂度。
- GitHub 正式发布 tag 中的版本部分必须遵循 SemVer，因此不接受 `v01.2.3` 这类数字标识符含前导零的 tag；这是仓库的 tag 命名约束，不是对应用代码的约束。
- 开发提交会生成 `AppVersion=<base>+dev.<first-parent-distance>.g<short-sha>` 和 `BuildType=development`，例如 `1.1.1+dev.8.g0163298b`。
- 基础版本取 first-parent 历史上最近的可达正式发布 tag；Git 会选择无歧义的提交缩写。
- `CommitSHA` 始终保留完整提交 SHA，`BuildTime` 始终使用 UTC 构建时间戳。
- 开发版构建元数据用于标识具体产物，不决定正式版本顺序或 API 兼容性。CLI 与后端的兼容性由下方独立的 API 版本契约决定。

哪些提交会启动哪些发布 workflow、以及这些 workflow 产出什么，见 [发布 Workflow](#发布-workflow)。

## CLI / 后端 API 兼容版本

这套约定只适用于由用户独立安装和升级的 CLI 所调用的 API；由管理员统一部署的前端不在其范围内。

兼容性检查用于帮助用户定位命令失败的原因。检查通过后，用户在常规排障中应能排除 API 版本不匹配，转而根据实际报错检查输入、权限、网络或平台状态。声明支持的版本范围时，应确保这一结论适用于 CLI 文档中公开的操作及其正常使用条件。

- 后端常量位于 `backend/internal/version/api.go`，CLI 常量位于 `cli/internal/version/version.go`。
- `APIVersion` 是双方共享、只增不减的 API 契约计数器。CLI 所用的 API 契约发生变化后，后端与 CLI 必须携带相同的当前值。
- 即使路径和请求 / 响应结构未变，新增 CLI 用户可感知的错误类型、作业类型，或改变对外处理语义，使旧 CLI 可能缺失重要信息或误解结果时，也须同步提升 `APIVersion`。修复小 bug、纠正原本错误逻辑或恢复预期行为，以及不影响 CLI 用户的内部调整，通常不提升；按实际用户影响判断，不把每次后端修改机械地视为 API 变化。
- `1` 是首个正式契约版本；`0` 不得作为受支持的正式契约版本发布。握手接口明确报告 `0` 时，CLI 将其视为早于正式契约的旧版本，以便说明哪个最低版本条件不满足；字段缺失或负数仍表示未知或非法。
- 双方分别维护自己所需的最低对方版本：后端维护 `MinSupportedCLIAPIVersion`，CLI 维护 `MinSupportedBackendAPIVersion`。两者不要求相等，也不能仅因 `APIVersion` 增长就自动提升。
- 分别根据受影响的命令和选项与旧版对方配合时的实际行为判断最低版本。如果已知的契约差异会让文档所列的操作失败或产生错误结果，且没有等价回退，就将该侧的最低版本提升到首次提供所需契约的对方 API 版本。能够按约定行为完成同一操作的回退路径可以维持兼容。
- 每个修改 CLI 所用 API 的 PR，都必须在描述或验证记录中写明版本决策；不调整时也要写明“不变”及原因。

下表用于举例说明如何应用这一原则，具体决策以受影响操作的实际行为为准。

| 变更示例 | `APIVersion` | 最低对方版本 |
|------|--------------|--------------|
| 仅后端实现、恢复预期行为的小 bug 修复、仅前端使用的 API 或仅 CLI 本地行为 | 不变 | 不变 |
| 新增只能通过新后端接口执行的 CLI 命令 | 后端与 CLI 同时加一 | CLI 的最低后端版本提升至提供该接口的版本。旧 CLI 的命令仍按约定工作时，后端的最低 CLI 版本保持不变 |
| 新增字段或行为，CLI 与旧版对方配合时仍可得到相同的约定结果 | CLI 所用契约变化时，后端与 CLI 同时加一 | 能维持约定结果的一侧保持不变 |
| 修改或删除 CLI 所用的路径、方法、必填字段、字段类型、含义、鉴权要求或响应结构 | 后端与 CLI 同时加一 | 无法与旧版对方按约定完成操作的一侧提升 |
| CLI 开始强依赖后端 API 契约中已经存在的能力 | 不变 | 没有回退路径时，将 CLI 的最低后端版本提升至首次提供该能力的 API 版本 |

CLI 请求携带 `User-Agent: crater-cli/<product-version>` 与 `X-Crater-API-Version: <APIVersion>`。这些 Header 是不可信的诊断信息；后端不得据此鉴权、判断兼容性、切换响应结构或强制拒绝请求。只有显式执行 `crater compatibility` 诊断命令时才调用公开的 `GET /api/cli/compatibility`；普通业务命令不执行握手，也不得受兼容性结果门禁。

## 跨模块规则

- **前后端身份一致**：管理员视图只调管理员接口（URL / 函数名带 `admin` 前缀），普通用户调用户接口；前后端两侧需对应。
- **功能上线同步文档**：新功能或重大变更须同步修订 `website/` 文档。
- **配置结构变更同步 chart**：改动涉及配置结构时，须同步更新 `charts/` 与 `charts/crater/README.md`。开发 PR 保持共享 Chart 版本不变，配置改动累计到维护团队统一发布；`version` 与 `appVersion` 保持相同，在正式发布准备时按 `charts/CONTRIBUTING.zh-CN.md` 统一提升。

### 镜像与正式 Chart 的配置兼容

镜像更新比 Helm Chart 发布更频繁。新镜像默认应兼容当前已发布的正式 Chart、该版本支持的 values（含用户覆盖配置），以及它渲染出的配置和部署清单，能够启动并保持已有功能正常。例如，当前正式 Chart 为 `1.4.5` 时，以该已发布版本作为兼容基线。

- 新增配置优先采用合理的应用默认值或按需启用方式。缺少新字段时，已有功能应继续正常工作；只在开发中的 Chart 添加默认值，无法覆盖仍使用正式 Chart 的部署。
- 使用正式 Chart 的配置验证受影响的启动路径和已有功能，覆盖有代表性的受支持覆盖配置，并检查缺少新配置时新功能的行为。记录基线版本、实际检查及结果。
- 每个开发 PR 都说明新镜像是否支持当前正式版本的配置文件，注明 Chart 基线及判断依据。无运行时或配置影响的改动，简述兼容性不受影响及原因即可。
- 必须显式配置，或团队基于其他考虑选择不同兼容边界时，允许例外。重点说明设计目标、考虑过的方案与取舍，以及为什么选择不保留兼容，例如为何需要管理员显式配置而不是采用隐式默认值。与维护团队沟通并确认该设计决定，再补充受影响的版本与功能、所需的 values 修改 / Chart 升级 / 迁移步骤及团队确认结果。相关管理员文档和发布说明同步升级指引。
- 开发 PR 保持共享 Chart `version` / `appVersion` 不变。values、模板等配置改动及其文档随开发合入，平台侧先累计这些变更，不逐次发布新的 Helm 包；正式发布准备时，由维护团队统一升版并通过 tag 发布。开发镜像继续按现有 workflow 发布。

## 维护开发约定

新增或修改开发约定时，必须保持权威来源清晰：

- 开发约束与期望工程结果写入合适的 `CONTRIBUTING`：全仓库规则写根文档，模块规则写模块文档，CLI 行为契约写入 `cli/docs/*`。
- `.github/instructions/*` 用作审查清单并引用 `CONTRIBUTING`；可以重复重要 MUST / SHOULD 检查项，但不能成为独立规则源。
- `skills/` 用于 Agent 任务路由、AI 开发流程与操作指引。Skill 应引用相关 `CONTRIBUTING`，并可把重要约定重复为高优先提醒。
- 若规则主要约束 AI 开发过程，可写在对应 Skill；若规则影响最终代码、文档、API、UI、Chart 或测试结果，则必须先沉淀到 `CONTRIBUTING`。

## Agent Skills

仓库在 `skills/` 下随附面向开发者的 Agent Skills，指导 AI Agent 完成 Crater 开发任务。功能、边界与各 Skill 职责见 [skills/README.md](../../skills/README.md)。

从 GitHub 列出可用 Skill：

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/skills -l
```

为受支持的 Agent 全局安装全部 Crater 开发 Skill：

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/skills -g --all
```
