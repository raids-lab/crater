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

### 公开站点与内置文档入口

公开站点使用 `defaultVersion`。前端镜像构建从应用的同一版本步骤传入 `CRATER_DOCS_EMBEDDED=true`、`CRATER_DOCS_APP_VERSION` 和 `CRATER_DOCS_BUILD_TYPE`：

| 构建场景 | 初始文档版本 |
| --- | --- |
| 公开文档站 | 清单中的 `defaultVersion` |
| 内置 `release` 且已有 `vX.Y.Z` 快照 | 对应的软件版本 |
| 内置 `development` | 本次构建源码中的 `latest` |
| 内置 `release`，尚无对应快照 | 发版构建源码中的 `latest`，并显示缺少独立快照的提示 |

导航、首页文档链接、默认搜索范围与旧 URL 跳转共用这一选择；稳定版标记仍由清单决定。已发布镜像保留随包文档，后补快照会更新在线站点，后续镜像构建可再纳入该快照。Next 配置、提示、机器索引和跳转脚本共用 `docsBuildContext()`。内置构建缺少软件版本或构建类型时直接报错。

HTML 与 Markdown 中指向本仓库 `main` 的源码链接会跟随当前文档的软件 ref；显式引用其他版本和其他仓库的链接保持原意。版本菜单与旧 URL 缺页回退统一使用 `missing-page=<原请求路径>`，以文本展示路径；静态跳转保留原 query 和 hash。

### 机器可读的公开文档

复用 Fumadocs 的 `includeProcessedMarkdown` 与 `getText('processed')`，由网页的同一份正文生成静态资源：

- `/crater/llms.txt`：平台定位、版本规则和全部语言/版本索引入口。
- `/crater/llms/<语言>/<版本>/index.json`：文档元数据及 Markdown、HTML 链接。
- `/crater/llms/<语言>/<版本>/<文档ID>.md`：包含元数据、标题、代码、表格、提示、图片说明/地址和已解析 Chart 组件的纯 Markdown。版本总览使用 `index.md`，分类总览使用 `user.md` 等名称。

Frontmatter 可按需声明 `audience`（`user` / `admin`）、`category`、`keywords` 和 `related`。构建自动根据 slug 生成稳定文档 ID，并补充版本、请求语言/源语言、缺译回退、来源路径、初始快照提交、Chart 版本和 `contentRevision`（渲染正文的 SHA-256）。内容修订标识对应实际导出文字，`docsCommit` 对应初始快照，后续纠错由 Git 记录。

消费端先选择已部署的软件版本，再选择语言，并检查 `translationFallback` 是否发生缺译回退。开发内容使用 `latest` 标记。文档解释概念与操作流程，当前表单协议提供真实字段、候选和约束，经授权的只读工具提供实时资源、配额和策略；功能变更时同步核对这些信息。Agent 可以独立接入这些文档入口。

导出范围只有 `content/docs/` 的产品文档，用户和管理员两类均为公开读者。内部资料需要独立的身份认证与发布边界，应放在公开集合及其资源目录之外。

### 文档覆盖维护清单与源码核查记录

功能变更或核查文档准确性时使用下表。文档路径相对于 `content/docs/<version>/`，源码路径相对于仓库根目录。源码静态核对与实机/功能检查分开记录；修改文档时同步更新对应正文、四语言文件（`zh`、`.en`、`.jp`、`.ko`）、站内链接、示例及本表对应行。

- **当前核查基准**：`latest` 正文对照 `0fb8a247`（已纳入 `main` 提交 `16ad6457`）；历史正式版快照对照实际 `v1.4.4`（`ce2950c7`）与 `v1.4.5`（`a9b8b6a6`）tag 源码（`git show <tag>:...`）。
- **整站构建与导出统一检查要求（适用于下表全部文档族）**：定稿后须在 `website/` 统一运行 `pnpm lint`、`pnpm test:docs`、`pnpm tsc`、`pnpm build` 与 `pnpm test:docs:export`（下表各行“仍待补充”不再重复列出，仅保留各自对应的业务或集群核验项）。当前状态：`pnpm lint`、11 项 `pnpm test:docs` 脚本测试、`pnpm tsc`、`pnpm build` 与 2 项 `pnpm test:docs:export` 导出测试均已通过（产出 `700` 个 HTML 及对应 Markdown 文档页、`12` 个语言版本索引、`253` 个旧 URL 跳转）。

#### 已核查文档族记录

| 文档 / 适用版本与语言 | 问题 | 源码依据 | 修正 | 验证 | 仍待补充 |
| --- | --- | --- | --- | --- | --- |
| `user/quick-start/job-configuration.md`（`latest`；`zh`、`en`、`jp`、`ko`） | 将提交前拒绝混入入队 `Pending`；误写后端解析 `tensorboardLogDir` 相对路径及仅由 Shell 展开环境变量；误称镜像架构筛选会直接约束运行架构；过度陈述可放置性与队内配额触发范围；缺少 Web Custom `Shell` 下拉映射、WebIDE `/home/<user>/workspace` 挂载差异与存储配额前提 | `frontend/src/routes/portal/jobs/new/{webide,jupyter,single,pytorch-ddp,tensorflow-ps}-job.tsx`；`frontend/src/components/form/image-form-field.tsx`；`frontend/src/utils/tensorboard.ts`；`backend/pkg/utils/tensorboard.go`；`backend/internal/handler/vcjob/{vcjob,lifecycle,util,custom}.go`；`backend/pkg/vcjob/admission/admission.go`；`backend/internal/service/queue_quota_service.go`；`backend/internal/util/quota.go`；`charts/crater/templates/job/custom-start-configmap.yaml` | 区分创建前拒绝与入队 `Pending` 并链接 `./job-lifecycle.md`；澄清前端架构筛选与提交完整 `image.archs` 差异（多架构镜像配合节点控制固定节点）、基于当前节点/约束的可放置检查与管理员启用且配置有效限额时才校验队内配额；补充 Pod `env` 的 `$(VAR_NAME)` 前向引用顺序与后置 `NB_USER`/`NB_GID`/`NB_UID` 限制；更正 `TENSORBOARD_LOGDIR` 处理；新增 `Shell` 下拉与默认挂载/`workingDir` 对照表及存储配额启用前提 | 源码静态核对（基准 `0fb8a247`，审阅收尾基于 `7941e8e8`）；磁盘确认四语文件与 `./job-lifecycle.md` 目标均存在 | 无 |
| `user/quick-start/interactive.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 示例仍为旧版 `20260922` 且含实验室用户名与私有 Harbor 镜像；缺少 `20261103` 的 `sysAdminEnabled`、`tensorboardLogDir`、`subPath: "user"`；未区分 Jupyter 与 WebIDE 默认挂载及存储配额前提 | `frontend/src/components/form/types.ts`（`MetadataFormJupyter` `20261103`）；`frontend/src/utils/form.ts`；`jupyter-job.tsx`；`webide-job.tsx`；`backend/internal/util/quota.go`（`HEAD`、`v1.4.4`、`v1.4.5`） | 将 12 份示例升级为 `20261103`（`latest` 中 `alertEnabled: false`，`v1.4.4`/`v1.4.5` 中为 `true`），改为通用占位符与必填字段说明，补充 WebIDE 持久化差异与存储配额前提；历史版不引入 `job-configuration.md` 链接 | 三版本源码核对。实测：12 份多语模板 JSON 均通过对应版本真实 `importFromJsonString`、迁移逻辑及 `jupyter-job.tsx` `formSchema` 校验（非法 `type`/挂载均被拒绝，`latest` 通过 `sysAdminEnabled` 重置与绝对日志路径校验） | 无 |
| `user/quick-start/batchprocess.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 误称 Custom 默认挂载 `/mnt/`；启动命令使用 `cd /mnt/mnist;\npython train.py` 且建议整段命令套外层引号；MNIST 使用未挂载的 `../data`；`v1.4.4`/`v1.4.5` 残留 `sleep 600;//...` 语法错误 | `frontend/src/routes/portal/jobs/new/single-job.tsx`；`backend/internal/handler/vcjob/custom.go`；`backend/internal/util/quota.go`（`HEAD`、`v1.4.4`、`v1.4.5`） | 先说明默认 `user` -> `/home/<user>`、`workingDir` 与 `/crater-start.sh`，再示例自定义挂载 `/mnt/mnist`；命令改为 `cd /mnt/mnist && python train.py` 并禁止外层引号；MNIST 路径统一为 `./data`（`/mnt/mnist/data`）并补下载/离线与 GPU 前置条件；修复 `sleep 600 # ...` | 三版本源码核对。实测：四语 Python AST 一致性通过；真实 `sh` 验证存在挂载时可启动训练、`cd` 失败时立即阻断而不调用训练 | 在集群执行完整 GPU/PyTorch MNIST 训练 |
| `user/quick-start/jobtemplate.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 中文版存在笔误（“通过通过”、“更行”）；`latest` 缺少 `20261103` 迁移与 `subPath: "user"`/`tensorboardLogDir`/`sysAdminEnabled` 导入核对说明；`v1.4.4`/`v1.4.5` 缺少导入导出与复现说明 | `frontend/src/components/form/types.ts`；`frontend/src/utils/form.ts`（`HEAD`、`v1.4.4`、`v1.4.5`） | 修正中文笔误；`latest` 补充 `20261103` 迁移与导入后核对项；`v1.4.4` 与 `v1.4.5` 同步补全四语配置导入导出与复现建议（不链接 `job-configuration.md`） | 三版本源码核对；迁移与导入行为已通过 12 份 `interactive*.md` 真实表单导入校验 | 无 |
| `user/quick-start/pytorch-ddp.md`（`latest`；`zh`、`en`、`jp`、`ko`） | 引用上游 Volcano `pytorch.go` `v1.13.0` 而非仓库配置的 `1.10.0`；遗漏默认未设置 `workingDir`/`command` 与 `RunAsUser: 0` 语义；`jp`/`ko` 缺少持久化输出提示 | `backend/deployments/volcano/{README.md,values.yaml}`（`1.10.0`）；`pytorch-ddp-job.tsx`；`backend/internal/handler/vcjob/{pytorch.go,util.go}`；`v1.10.0` 与 `v1.13.0` `pytorch.go` 对比 | 调整上游链接至 `v1.10.0`（说明核心环境变量注入逻辑与 `v1.13.0` 一致）；补充默认值与 root 命令执行语义；四语统一前置条件与持久化检查点说明 | 源码静态核对（基准 `0fb8a247`）。实测：通过 capture 入口测试 DDP shell 启动模板，确认 `WORLD_SIZE`、`RANK`、`MASTER_ADDR` 与 `MASTER_PORT` 正确展开为 `torch.distributed.run` 参数 | 在集群执行多机 GPU PyTorch DDP 完整训练 |
| `user/quick-start/tensorflow-ps.md`（`latest`；`zh`、`en`、`jp`、`ko`） | 遗漏默认未设置 `workingDir`/`command`、`[sh, -c, command]` 以 `RunAsUser: 0` 执行、`tensorflow.go` 中 `env`/`svc` Job 插件参数为空，以及 `worker-0` 作为 chief 写 TensorBoard 约定 | `backend/internal/handler/vcjob/{tensorflow.go,util.go}`；`tensorflow-ps-job.tsx`；`frontend/src/i18n/locales/zhCN/translation.json` | 补充 `env`/`svc` Job 插件行为（插件参数为空，平台不生成 `TF_CONFIG`）、`workingDir`/`command` 执行规则及 `worker-0` chief 写摘要约定并同步四语 | 源码静态核对（基准 `0fb8a247`）。实测：四语 Python AST 一致性通过；临时 fixture 替换主机列表并使用 stub `train.py` 运行 `bootstrap.py`，验证 `ps-0`/`worker-0`/`worker-1` 的 `TF_CONFIG` 角色生成与入口环境变量传递 | 在集群执行完整 GPU/分布式 TensorFlow PS 训练 |
| `user/toolbox/tensorboard-panels.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 将五类作业默认目录统写为 `/home/<用户>/tensorboard-runs/<作业名>`（WebIDE 实际为 `/home/<用户>/workspace/tensorboard-runs/<作业名>`）；缺少 `TENSORBOARD_LOGDIR` 转换、占位符替换及 CLI/API `envs` 传参规则 | `webide-job.tsx`；`jupyter-job.tsx`；`single-job.tsx`；`pytorch-ddp-job.tsx`；`tensorflow-ps-job.tsx`；`frontend/src/utils/tensorboard.ts`；`backend/pkg/utils/tensorboard.go`；`vcjob.go`（`HEAD`、`v1.4.4`、`v1.4.5`） | 区分 WebIDE 与其余四类作业默认路径；说明前端注入 `TENSORBOARD_LOGDIR`、后端仅替换 `__CRATER_JOB_NAME__`、真实 event 文件与持久化校验及 `worker-0` chief 约定并同步三版本四语 | 三版本源码静态核对（`HEAD`、`v1.4.4`、`v1.4.5`） | 无 |
| `admin/chart.mdx`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 虚构 5 个监控键（`prometheus.*`、`grafana.*`、`monitoring.timezone`）；误写 `grafanaProxy` 会部署 Grafana；`v1.4.4`/`v1.4.5` 的 LDAP `uid`/`gid` 默认值误写为 `""`；`tls` 误写为填 Base64；未说明 `cronjobConfig` 无渲染模板；误写或遗漏 `readOnlyMany`、`postgres.TimeZone`、`tensorboard.affinity` 以及将 `storage.pvcName` 误写为“同步作为” `backendConfig.storage.pvc.readWriteMany` | `charts/crater/{values.yaml,README.md}`；`charts/crater/templates/{_helpers.tpl,grafana-proxy/*,ingress/*,crater-agent/*,crater-backend/*,cronjob/*,storage-server/{rwxpvc,deployment}.yaml}`；`backend/pkg/config/config.go`；`backend/internal/util/volumes.go`（`HEAD`、`v1.4.4`、`v1.4.5`） | 删除虚构键；按配置场景重写并引导完整参考至 `helm-docs` 生成的 `charts/crater/README.md`，保留 `<ChartBadge />` 与 `backendConfig.port`；更正 `grafanaProxy`、明文 PEM `tls`、`cronjobConfig`、`readOnlyMany`（可空字符串，仅对已判定只读的挂载选用 RO PVC）、明确 `storage.pvcName` 与 `backendConfig.storage.pvc.readWriteMany`（后端用于为作业配置共享挂载）为两独立字段并补充在 `namespaces.job` 下 `storage.create: false` 复用已有 `ReadWriteMany` PVC 的 YAML 示例、`tensorboard.affinity`（要求节点缺少 `nvidia.com/gpu.present` 标签）、`postgres.TimeZone` 与 `dbBackup.timeZone` 独立配置及三版本字段边界 | 三版本源码与模板核对（审阅收尾基于 `7941e8e8`）。复用已有 PVC 示例三版本（`latest`、`v1.4.4`、`v1.4.5`）定向 `helm template` 渲染验证通过：`storage.create: false` 时未在 `namespaces.job`（`crater-workspace`）创建共享 PVC、`webdav-deployment` 引用 `crater-shared`、`backend-config` ConfigMap 中 `readWriteMany=crater-shared`，且 12 篇 `chart*.mdx` YAML 示例与已验证配置一致；上轮静态链接、跨版本字段泄漏与 Chart 占位符检查通过 | 在目标集群验证除复用已有 PVC 示例外的其余 Chart 场景 |
| `admin/deployment/volcano.mdx`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 误写静态 `lab-a`/`lab-b` + `ResourceQuota` 队列模型；将 Job 插件 `svc` 混入调度器插件并列入未启用的 `numa-aware`；声称 `gang` 保证 Pod 同时启动；将 `LLaMA-Factory` 误归属 ACT Lab；缺少仓库根目录 `-f` 路径与 `1.10.0`/`v1.13.4` 区分 | `backend/deployments/volcano/{README.md,values.yaml}`；`backend/pkg/vcqueue/queue.go`；`backend/internal/handler/account.go`；`backend/internal/handler/vcjob/*.go`；`backend/go.mod`（`HEAD`、`v1.4.4`、`v1.4.5`） | 说明 Volcano `1.10.0`（Go API `v1.13.4`）、动态 Account/User 队列层级（`default`、`q-a<id>`、`q-a<id>-u<id>` 及账户叶队列）、真实调度 `actions`/插件（不含 `numa-aware`）、`svc`/`pytorch` 为 `vcjob.spec.plugins`、按 `minAvailable` 组调度语义、第三方 `LLaMA-Factory`、仓库根目录 `-f backend/deployments/volcano/values.yaml` 与版本内有效链接 | 三版本源码核对；静态链接与越界字段检查通过 | 在真实 Kubernetes/Volcano 集群验证部署与调度 |
| `user/toolbox/cli.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇；为 `v1.4.4`/`v1.4.5` 补齐 `jp`/`ko`） | 缺少产品版本与 API 版本对照（`latest` 13/12/13、`v1.4.5` 11/11/8、`v1.4.4` 8/8/8，npm `latest` 为 `1.4.5`）、`crater compatibility` 诊断定位、`--json` 流与退出码（`0/1/2/3/4/5`）、GPU `--gpu`/`--gpu-resource` 示例、`file mkdir` 及 `cli/skills/`；`v1.4.4`/`v1.4.5` 缺少 `jp`/`ko` | `cli/internal/version/version.go`；`backend/internal/version/api.go`；`cli/docs/{COMMANDS.md,SPEC.md}`；`cli/cmd/{compatibility,job,resource,file_mutation}.go`；`cli/npm/*`；`cli/skills/*/SKILL.md`（`HEAD`、`v1.4.4`、`v1.4.5`） | 四语补齐版本锁定安装、API 兼容边界、`compatibility` 诊断、认证与账户上下文、JSON/退出码契约、Skills、`file mkdir` 与 CPU/GPU 提交示例；新增 `v1.4.4`/`v1.4.5` `cli.jp.md`/`cli.ko.md`；严格隔离 `v1.4.4`（无 `admin job exec`）与 `v1.4.5`（无 `job queue`/`user fields`） | 三版本源码核对。实测：在 `cli/` 目录执行 `go test ./cmd` 的 7 个 CLI 契约父测试（含版本错误映射、未知字段拒绝、DTO 校验）通过；三版本真实二进制共 63 条 `--help` 检查通过；本地编译 CLI 实测 `version --json` 走 `stdout` exit 0，空 `XDG_CONFIG_HOME` 下 `job ls --json --no-interactive` 走 `stderr` `usage_error`/`ERR_NOT_FOUND` exit 2，未知 flag 走 `stderr` `usage_error`/`ERR_INVALID_FLAG_VALUE` exit 2 | 对真实后端执行 `job create`/`job exec`/`npx skills add` |
| `user/file/file.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 空间权限表述笼统（遗漏 `RO`/`AO` 与 `RW` 差异及 `ImageCreate` 强制只读）；未区分文件管理物理删除与取消共享/删登记记录；缺少 `CheckStorageQuota` 启用条件；挂载路径写死 `/home/user` | `backend/internal/util/{volumes.go,quota.go}`；`backend/internal/storage/{file,upload,mkdir,remove}.go`；`backend/dao/model/const.go`；`backend/pkg/packer/buildkit.go`；`file-system-table.tsx`；`jupyter-job.tsx`（`HEAD`、`v1.4.4`、`v1.4.5`） | 补充 `user`/`account`/`public` 在文件管理、普通作业与镜像构建（`ImageCreate` 恒只读）的统一权限矩阵，区分物理删除与取消共享/删记录，准确说明 `CheckStorageQuota` 条件（开启配额且 `volumeMounts` 非空，`latest` 计入大文件上传暂存字节），并在 `v1.4.4`/`v1.4.5` 保留 1GB 上传限制 | 三版本源码核对（`HEAD`、`v1.4.4`、`v1.4.5`）；静态链接与 `v1.4.4`/`v1.4.5` 版本边界检查通过 | 无 |
| `user/file/sharefile.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 误称共享文件无条件允许他人读写、创建弹窗仅显示个人/账户可写目录；把顶部“编辑”操作错写为“重命名”并遗漏管理员权限；保留未合入路线承诺并混淆取消共享/删记录/删物理文件 | `volumes.go`；`dataset.go`；`dataset_path_policy.go` 与 `path_policy.go`（仅 `v1.4.5`/`latest`）；`data-create-form.tsx`；`data-detail.tsx`（`HEAD`、`v1.4.4`、`v1.4.5`） | 更正 `editable` 挂载读写语义（界面默认 `sharefile` 可编辑、`dataset`/`model` 只读）、只读文件页签、`isrw={false}` 路径选择器、`v1.4.5`/`latest` 路径策略说明、顶部操作与取消共享/删记录/删文件区分，移除未合入承诺并同步四语 | 三版本源码核对（`HEAD`、`v1.4.4`、`v1.4.5`）；静态链接与 `v1.4.4` 无 `path-policy` 泄漏检查通过 | 无 |
| `user/file/dataset.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 保留未合入加速/移动承诺与错误的共享文件可读写对比；未区分取消共享、删数据集记录、删下载任务（仅管理员）与删物理文件 | `volumes.go`；`path_policy.go`；`dataset.go`；`modeldownload.go`（`canDeleteDownload`、`DeleteDownload`）；`data-create-form.tsx`；`data-detail.tsx`（`HEAD`、`v1.4.4`、`v1.4.5`） | 对齐 `sharefile.md` 的 `editable` 语义，区分取消共享 / 删记录 / 管理员删下载任务（停活跃 Job 且保留文件）/ 删物理文件，在 `v1.4.5`/`latest` 补路径策略说明并同步四语 | 三版本源码核对（`HEAD`、`v1.4.4`、`v1.4.5`）；静态链接与 `v1.4.4` 边界检查通过 | 无 |
| `user/file/model.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 缺少与 `editable` 挂载语义、取消共享/删记录/删物理文件区分、仅管理员删下载任务及 `v1.4.5`/`latest` 路径策略的一致说明 | `volumes.go`；`path_policy.go`；`dataset.go`；`modeldownload.go`；`data-create-form.tsx`；`data-detail.tsx`（`HEAD`、`v1.4.4`、`v1.4.5`） | 四语统一 `editable` 挂载语义、取消共享 / 删记录 / 管理员删下载任务 / 删物理文件区分，以及 `v1.4.5`/`latest` 专属路径策略说明 | 三版本源码核对（`HEAD`、`v1.4.4`、`v1.4.5`）；静态链接与 `v1.4.4` 边界检查通过 | 无 |
| `user/file/download-quota.md`（`latest`、`v1.4.5`、`v1.4.4`；`zh`、`en`、`jp`、`ko`，共 12 篇） | 提及“删除”释放配额预占，但未说明删除下载任务记录仅限平台管理员且保留已存储文件 | `backend/internal/service/model_download_quota.go`；`backend/internal/handler/modeldownload.go`（`DeleteDownload`、`canDeleteDownload`）（`HEAD`、`v1.4.4`、`v1.4.5`） | 在三版本四语中明确删除下载记录仅限平台管理员操作，会终止活跃下载 Job、释放预占并保留已下载文件 | 三版本源码核对（`HEAD`、`v1.4.4`、`v1.4.5`）；静态链接检查通过 | 无 |
| `user/quick-start/job-lifecycle.md`（`latest`，新增；`zh`、`en`、`jp`、`ko`） | 缺少提交拒绝与入队区分、界面阶段说明、调度扩展阻塞、锁定延期、计费检查与排障的用户指南 | `backend/internal/handler/vcjob/{lifecycle,jupyter,custom,vcjob,phase}.go`；`backend/pkg/vcjob/admission/admission.go`；`queue_quota_service.go`；`billing_service.go`；`decision.go`；`approvalorder.go`；`backend/pkg/cleaner/delete.go`；`backend/pkg/reconciler/vcjob-reconciler.go`；`vcjob.ts`；`job-phase-badge.tsx`；`frontend/src/utils/{resource,billing}.ts`；`billing-price-preview.tsx`；`board.tsx`；`overview/*`；`detail/index.tsx`；`i18n` 文案 | 新增四语指南，覆盖面向用户的提交拒绝原因（基于当前节点/约束的可放置检查、启用且配置限额时的队内上限）vs. 入队、精简为 6 类用户可见阶段（区分进程结束与集群 Pod 回收进度，以及自动清理按原因/阶段显示停止或释放）、队列看板排查与入队阻塞条件/原因码（不枚举内部顺序）、仅 `Running` 状态显示的申请锁定入口与 `1..12h` 自动审批规则、理论每小时预览单位与分开计算的实际结算记录（启用运行中周期结算与结束结算）、常用操作及按症状排障表，并接入 `user/quick-start/meta*.json` | 源码与 i18n 文案核对（基准 `0fb8a247`，审阅收尾基于 `7941e8e8`）；上轮静态行数与链接检查通过（`0` 失效链接） | 在真实集群核验状态流转与锁定审批操作 |
| `admin/more/job-cleanup.md`（`latest`，新增；`zh`、`en`、`jp`、`ko`） | 缺少整合 PR #646 清理策略、低 GPU 利用率检测、锁保护、告警去重与 CronJob 并发审计的管理员指南 | `cleanup_gpu.go`；`backend/pkg/cleaner/*`；`backend/pkg/cronjob/*`；`migrate.go`；`alert.go`；`backend/internal/handler/operations/{clean,cronjob,lock}.go`；`approvalorder_approve.go`；`frontend/src/routes/admin/cronjobs/*` | 在 `admin/more/job-cleanup` 新增四语指南：记录保存策略参数、any-GPU `DCGM_FI_DEV_GPU_UTIL` 检测与 `insufficient_gpu_data` 跳过、未配置类别不清理、策略暂停期间手动立即执行、锁过滤与删前复核、单策略互斥与 2 分钟/150 秒超时、通知去重及执行记录 | 源码与 `cronPolicy.*` i18n 核对（基准 `0fb8a247`）；静态行数、链接及 title-only `admin/more/meta*.json` 自动发现检查通过 | 在真实 CronJob/Prometheus 环境核验 |

#### 仍存覆盖缺口（尚未逐篇源码审计）

| 领域 | 现有文档 | 核对源码/契约 | 仍缺内容 |
| --- | --- | --- | --- |
| 镜像：Dockerfile、Envd、Pip/Apt、快照 | `user/image/`、`admin/image/` | `frontend/src/routes/portal/env/images/`；镜像构建 handler | 合并重复引言，更新构建失败排查示例 |
| 管理员存储部署 | `admin/deployment/storage` | 存储部署清单与存储 handler | 对照当前 CephFS/PVC 配置核查管理员存储部署文档 |
| 管理员下载配额与 TensorBoard 面板 | `admin/more/model-download-quota`、`tensorboard-panels` | 下载/配额与 TensorBoard 管理端 handler 及 Chart 参数 | 对照当前 handler 与历史 release tag 核查管理端页面 |
| 账户、资源配额与完整计费 | `user/quick-start/user-account`；CLI 账户命令 | `frontend/src/routes/admin/accounts/`；`backend/internal/handler/{account,quota,resource}.go`；`backend/internal/service/billing_service.go` | 补充配额与计费完整案例（资源单价、费用估算、结算与余额不足处理） |
| 管理员审批工单与已保存策略管理 | `admin/index`；CLI `order`/`admin-job` 契约 | `backend/internal/handler/operations/`；`backend/internal/handler/approvalorder*.go`；`frontend/src/routes/admin/cronjobs/` | 补充 `admin/more/job-cleanup.md` 之外的审批流与锁/策略管理指南 |
| 监控与排障 | `user/toolbox/logger`、`user/problems/`、`admin/deployment/prometheus` | 用户/管理员监控页；作业事件和日志 | 在日志、常见问题与 Prometheus 文档中扩充按症状定位事件与原因的示例 |
| 调度 | `admin/more/scheduler-extender` | 调度扩展、队列准入及配额逻辑 | 补齐 `admin/more/scheduler-extender.mdx` 译文（当前回退中文）并对照扩展源码核查 |
| Agent、注册审批与用户字段 | `user/crater-agent`；`admin/more/crater-agent`、`user-approval`、`user-fields` | Agent/审批/身份配置和表单 | 随能力合入同步文档，未合入功能不写为已发布 |
| 管理员集群快速入门与部署 | `admin/quick-start`、`deploy-on-cluster` | `charts/crater/values.yaml`；部署模板 | 结合 `admin/chart.mdx` 核查集群安装与升级流程 |

### 资源与构建体积

快照脚本从指定文档提交复制已跟踪的 public 资源，并排除 `public/docs-assets/`，避免递归复制旧快照。当前资源为多语言首页截图、品牌标识和版权说明。产品截图优先放在对应文档目录；Pagefind 与构建产物不加入 Git。仅用于 PR 的截图放在 PR 附件中。

新增版本时记录构建耗时、`out/` 字节数/文件数、正文/Markdown 页数以及 `public/docs-assets/` 体积。前端镜像包含完整静态导出，静态字节数影响镜像大小，但不等于浏览器首屏传输量。先保留完整快照，再依据实际增长决定保留策略。

独立的旧 `website/.gitlab-ci.yml` 已使用公开 `node:22.17.0` 并显式安装 pnpm。仓库目前记录的构建/发布入口为 GitHub Actions；启用该独立 GitLab 流水线前，核对项目配置的 CI 路径及部署归属。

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
| `pnpm test:docs:export` | 构建后检查 Markdown、索引、链接、资产与版本元数据 |
| `pnpm lint` | 对 `website/` 运行 ESLint 检查 |
| `pnpm tsc` | 对 `website/` 运行 TypeScript 类型检查 |
| `make pre-commit-check` | 提交前运行文档检查（WebP 图片与 Chart 版本占位） |

当前所有版本在同一文档框架下通过一次 `pnpm build` 统一发布，公开站点默认入口指向 `defaultVersion` 对应的最新正式版，`latest` 标记为开发版。构建末尾会为未带版本号的旧文档 URL 生成静态跳转页以保留历史链接，跳转时保留 `query` 与 `hash`，且跳转页带有忽略标记，不会被 Pagefind 索引。

在 CI 中，[`.github/workflows/docs-build.yml`](../.github/workflows/docs-build.yml) 依次执行 `pnpm test:docs`、`pnpm lint`、`pnpm build`，并在构建完成后立即运行 `pnpm test:docs:export`，随后执行非 WebP 图片检查。改动导出 Markdown、导航元数据、链接、静态资源或版本清单时，本地也应在 `pnpm build` 后执行 `pnpm test:docs:export`。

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
- 涉及文档站时，在 `website/` 运行 `make pre-commit-check`、`pnpm lint` 和 `pnpm tsc`；修改正文页面、导航元数据、链接、静态资源或导出逻辑时，还需在 `pnpm build` 后运行 `pnpm test:docs:export`。
- 检查链接、示例、术语和 Chart 版本占位。
- 要求开发者人工阅读变更文档，并判断关键背景、步骤和运维细节是否完整。
- 如果前端 / UI 文档涉及用户可见行为，PR 中按需附截图。
