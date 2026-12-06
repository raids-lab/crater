[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# 为 Crater 文档贡献

本文档覆盖 `website/` 中的产品文档，以及 `docs/`、各模块 `.md` 等仓库内开发者文档。请先阅读仓库根 [CONTRIBUTING](../docs/zh-CN/CONTRIBUTING.md)，了解全仓库流程、PR 要求和文档人工阅读检查规则。

新增、移动或修改用户文档、部署文档、排障文档、贡献者文档或生成文档引用时，使用本文档。

## 选择正确的文档位置

每次文档改动都先判断读者是谁。

- **`website/`** 面向平台用户：集群用户和集群管理员。这里的管理员也属于平台用户。部署、使用、管理、排障和运维指导放在这里。除非为了说明用户可观察行为，否则避免加入代码级实现细节。
- **`docs/` 和模块级 Markdown** 面向需要和代码打交道的开发者 / 贡献者。架构说明、开发流程、实现取舍、维护说明和贡献者设计记录放在这里。
- **README** 保持面向使用者且简洁，不要变成内部开发手册。

如果文档放错位置，应移动到合适位置，而不是复制出多套相互竞争的说明。

## 多版本文档维护

`website/content/docs/` 下的产品文档按 Crater 版本组织，并由 [`website/docs-versions.json`](docs-versions.json) 统一声明：

- **版本清单（`website/docs-versions.json`）**：列出 `defaultVersion`（初始默认 `v1.4.5`）和 `versions`（初始包含 `v1.4.5`、`v1.4.4` 与 `latest`）。正式版条目记录软件 tag（`id`、`ref`）、发布提交 `commit`、`chartVersion` 与 `appVersion`，以及初始文档来源 `docsRef`、`docsCommit`；`latest` 跟踪 `main`。
- **开发版与正式版快照**：`website/content/docs/latest/` 为随 `main` 持续维护的正文（站点中标记为开发版）；`website/content/docs/vX.Y.Z/` 面向软件版本 `vX.Y.Z`，初始内容可取自对应 tag，也可取自发版后经审阅的文档提交。已发布快照允许继续纠错与补充，但须保留该版本对应的软件行为语义；后续修订由 Git 历史记录。
- **自动维护范围**：自动翻译工作流处理 `latest` 和共享界面文件；正式版快照及其译文的纠错由维护者单独审阅。
- **四语言后缀与版本根目录**：每个版本目录均保留四语言文件后缀惯例（默认中文无后缀，其余依次为 `.en`、`.jp`、`.ko`），且版本根目录下的 `meta*.json` 须保持 `"root": "version"`。
- **分类导航**：使用 Fumadocs `DocsLayout`，版本设置 `root: "version"`，用户和管理员分类设置 `root: true`。各分类 `pages` 包含 `index`，让框架识别分类首页。在侧栏 banner 放置紧凑的分段分类切换，链接保留当前语言和版本；原生目录树只显示当前分类的章节。原生下拉只接收版本根，总览页不再重复显示分类树。快照脚本同步应用元数据约定并保留原有图标；导航样式位于 `src/components/docs/sidebar.css`。
- **静态资源归属**：文档正文引用的截图随各自版本/快照目录保存（例如 `content/docs/<version>/...`）；`website/public/` 下的公共资产（`docs-assets/` 除外）在生成快照时会拷贝至 `website/public/docs-assets/<tag>/`。

### 新增已发布快照

1. 先拉取目标 release tag，并核对 tag 与该 tag 中 `charts/crater/Chart.yaml` 的 `version`、`appVersion` 一致：

   ```bash
   git fetch origin tag vX.Y.Z
   ```

2. 在 `website/` 目录下执行快照命令：

   ```bash
   cd website
   pnpm docs:snapshot vX.Y.Z
   ```

   默认从该 tag 对应的 commit 提取文档与 `website/public/` 资产。若文档在软件发版后才补齐，使用 `pnpm docs:snapshot vX.Y.Z --docs-ref <已审阅的提交>`，并先确认该提交中 `content/docs/latest/` 的内容适用于目标软件版本。正文与资产均取自选定的文档提交，Chart 信息始终取自软件 tag。脚本记录两份来源提交，自动写入版本根 `meta*.json` 的 `"root": "version"`，并更新 `content/docs/meta.json` 与 `docs-versions.json`；若同名版本或目录已存在，脚本会拒绝覆盖。
3. 生成快照不会自动更改默认版本；需要切换站点默认展示的正式版时，由维护者显式编辑 [`website/docs-versions.json`](docs-versions.json) 中的 `defaultVersion`。
4. 已有正式版需要补充文档时，直接修改 `content/docs/vX.Y.Z/` 及对应的版本化资产，审阅相关译文后重新构建。软件 tag 与初始来源元数据保持不变，后续修改由 Git 历史记录。仍适用于开发版的纠错也应同步到 `latest`。

## 本地运行与构建文档站

修改 `website/` 时：

- 需要安装 NVM 和 pnpm v10+。
- Makefile 会在运行 pnpm 前自动安装并选择 `.nvmrc` 中声明的 Node.js 版本。

```bash
cd website
make install
make run
```

常用命令：

| 命令 | 用途 |
|------|------|
| `make install` | 使用配置的 Node.js 版本安装依赖 |
| `make run` | 启动本地文档站 |
| `make build` / `pnpm build` | 一次构建全部版本文档，生成搜索索引与旧 URL 跳转页 |
| `pnpm search:local` | 生成本地 Pagefind 搜索索引（输出至 `public/pagefind`） |
| `pnpm docs:snapshot vX.Y.Z [--docs-ref <已审阅的提交>]` | 从 tag 或经审阅的文档提交生成正式版文档 |
| `pnpm test:docs` | 检查快照来源、覆盖保护与旧链接跳转 |
| `pnpm lint` | 对 `website/` 运行 ESLint 检查 |
| `pnpm tsc` | 对 `website/` 运行 TypeScript 类型检查 |
| `make pre-commit-check` | 提交前运行文档检查（WebP 图片与 Chart 版本占位） |

当前所有版本在同一文档框架下通过一次 `pnpm build` 统一发布，默认入口指向 `defaultVersion` 对应的最新正式版，`latest` 标记为开发版。构建末尾会为未带版本号的旧文档 URL 生成静态跳转页以保留历史链接，跳转时保留 `query` 与 `hash`，且跳转页带有忽略标记，不会被 Pagefind 索引。

## 写作规则

- 文档必须与对应版本的实际代码和 Chart 行为一致。
- 面向目标读者写作。平台用户需要操作步骤和可观察行为；贡献者需要源码路径、架构和维护上下文。
- 将改动融入当前文档结构。不要因为需要补充新规则或细节，就在末尾追加孤立的补丁式说明；应整理相邻段落、列表或标题，让最终文档形成清晰、连贯的阅读脉络。
- 站内文档链接优先使用相对文档路径，以确保停留在当前阅读的版本与语言内；切换语言时保留当前版本，站内搜索默认限定为当前语言和当前版本。
- 正文截图和配图放在所属版本的文档目录内，随版本快照一并保存。
- 优先写清晰流程，而不是泛泛描述。必要时包含前置条件、预期结果、回滚或排障说明。
- 避免泄露密钥、内部 endpoint、私有集群名称或凭据。
- 文档改动必须按根 CONTRIBUTING 要求由开发者人工阅读检查后才能提交或推送。

## 术语

Crater 术语必须保持一致：

- **Account** / **账户** 特指 Crater 中的调度队列 / 计费账户概念，不要与通用登录账号混用。
- 已有明确产品含义的术语，应在 website 文档、UI 文案和贡献者文档之间保持一致。

## Chart 版本占位

`website/` 中涉及 `oci://ghcr.io/raids-lab/crater` 的 Helm 部署 / 安装 / 升级命令时，严禁硬编码 Chart 版本。

- 在需要 Chart 版本的部署命令附近放 `<CraterChartVersionNotice />`。正式版从 `website/docs-versions.json` 的快照元数据读取 `chartVersion`，`latest` 从当前 `charts/crater/Chart.yaml` 读取；`Chart.yaml` 源码链接也同步指向对应版本（正式版指向对应 tag，开发版指向 `main`）。提示文案保持简洁并同步所有翻译。
- bash/yaml 示例中使用 `<chart-version>`。
- 不要写 `--version 1.2.3` 这类字面版本示例。
- Chart 配置详情页使用 `<ChartBadge />`。

`docs/` 和贡献者文档没有 website 组件注入能力。需要写部署命令时，优先使用 `<chart-version>` 这类占位符。

## 提交文档改动前

- 确认文档位置符合目标读者，并位于正确的版本目录（`content/docs/latest/` 或对应的正式版快照）。
- 涉及文档站时，在 `website/` 运行 `make pre-commit-check`、`pnpm lint` 和 `pnpm tsc`。
- 检查链接、示例、术语和 Chart 版本占位。
- 要求开发者人工阅读变更文档，并判断关键背景、步骤和运维细节是否完整。
- 如果前端 / UI 文档涉及用户可见行为，PR 中按需附截图。
