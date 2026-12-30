[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# 为 Crater Backend 贡献

本文档覆盖 `backend/`，包括集成在同一个 Go 模块中的 `internal/storage/` 服务。请先阅读仓库根 [CONTRIBUTING](../docs/zh-CN/CONTRIBUTING.md)，了解全仓库流程、分支规则、PR 要求和跨模块约束。

修改 handler、service、DAO/model、数据库迁移、storage-server、后端配置或外部 API 行为时，使用本文档。

## 本地环境

### 工具链

- **Go**：`backend/go.mod` 当前要求 `1.25.4`。执行后端构建、测试或本地运行 target 前，先运行 `go version`。可用 [gvm](https://github.com/moovweb/gvm)（推荐 `v1.0.22`）在 `go.mod` 所在目录执行 `gvm applymod`，也可直接安装 Go。
- **kubectl**：必需，推荐 `v1.33`。运行项目需要 Kubernetes 集群；测试 / 学习可用 Kind 或 Minikube。

直接安装 Go 时可能需要：

```bash
export GOROOT=/usr/local/go        # 改成你的 Go 安装路径
export PATH=$PATH:$GOROOT/bin
go env -w GOPROXY=https://goproxy.cn,direct
```

## 本地调试

### 运行配置

推荐通过仓库根的统一配置 target（`make config-link`、`make config-status`、`make config-unlink`、`make config-restore`）管理本地配置。真实本地运行配置可能需要管理员提供 Kubernetes、数据库、网络或外部集成设置。不要提交私有配置。

后端通常需要和前端一起调试，并通过配置连接测试集群中已有的依赖服务。一般不需要在本机启动 PostgreSQL、复刻 Kubernetes，也不需要运行 Crater 的全部组件。如果需要完整的本地前后端体验，应同时运行主后端（`make run`）和 storage server（`make run-storage`）。文件浏览、上传 / 下载、数据集、模型，以及所有经前端 `/api/ss` 代理的请求都需要 storage server。如果当前任务不涉及存储相关页面或 API，可以暂时跳过 `make run-storage`，只运行主后端和前端。

Backend 使用：

- **`kubeconfig`**：Kubernetes 客户端配置。Backend 先读 `KUBECONFIG`；不存在则读当前目录的 `kubeconfig`。
- **`./etc/debug-config.yaml`**：服务端口、metrics/profiling、PostgreSQL、工作区命名空间 / 存储 / ingress、镜像仓库、SMTP、调度器和作业类型开关等应用配置。示例见 [`etc/example-config.yaml`](https://github.com/raids-lab/crater-backend/blob/main/etc/example-config.yaml)。
- **`.debug.env`**：执行 `make run` 时创建，被 git 忽略，用于个人配置；当前用于服务端口：

  ```env
  CRATER_BE_PORT=:8088
  ```

本机代理使用 Fake-IP 时，可在 Backend 进程中设置 `CRATER_AGENT_PERSONAL_LLM_DNS` 为受信任 DNS 服务的 `host:port`，用于解析个人模型地址。连接仍按公网 IP 与 HTTPS 校验。

### 本地运行

```bash
make run
```

服务正常后打开 Swagger UI：`http://localhost:<端口>/swagger/index.html#/`。

完整本地前后端调试可使用三个终端：

```bash
# 终端 1：主后端 API
cd backend
make run

# 终端 2：storage server，存储相关 UI/API 流程需要它
cd backend
make run-storage

# 终端 3：前端开发服务
cd frontend
make run
```

`make run` 是依赖本地环境的验证步骤，不是 Agent 默认必须执行的检查。`make build` 或测试可以通过，但 `make run` 仍可能因配置、Kubernetes 访问、数据库连接或网络访问缺失而失败。如果失败指向缺少配置、凭据、集群访问或管理员才能处理的环境问题，应停下来告知开发者需要检查什么，不要反复尝试。

常用 target：

| 命令 | 说明 |
|------|------|
| `make run` | 本地运行后端 |
| `make lint` / `make vet` / `make imports` | 代码检查与格式 |
| `make migrate` | 执行数据库迁移 |
| `make curd` | 生成 GORM CRUD 代码 |
| `make docs` | 生成 swag 文档 |
| `make pre-commit-check` | 手动运行 pre-commit 检查（`lint`、`docs` 与 `test`） |
| `make test` | 运行全部离线后端 Go 单测 / 竞态检测与 TensorBoard launcher 测试（不含可选 Agent 测试） |
| `make test-postgres` | 运行 PostgreSQL 16 集成测试（需配置 `CRATER_TEST_POSTGRES_DSN`） |
| `make build` / `make build-migrate` | 构建主程序 / 迁移程序 |
| `make run-storage` | 本地运行 storage server，默认端口为 `7320` |
| `make build-storage` | 只构建 storage server 二进制，不启动服务 |

## API 与 Handler 规则

- **按身份分路由**：管理员接口注册到 `Admin` 路由，用户接口注册到 `Protected` 路由，二者不可混用。
- **按身份命名**：管理员接口函数名加 `Admin` 前缀，用户接口函数名加 `User` 前缀。
- **同步外部 API 文档**：变更外部 API 必须同步 `swag` 注释；若判断无需修改注释，要明确说明。
- **判断 CLI 兼容版本**：每个 CLI 会调用的 API 都须遵守根贡献文档的 [CLI / 后端 API 兼容版本](../docs/zh-CN/CONTRIBUTING.md#cli--后端-api-兼容版本) 规则。共享契约计数器变化时同步更新 `internal/version/api.go` 和 CLI 常量；只有后端在没有回退路径时无法再服务旧 CLI，才提升 `MinSupportedCLIAPIVersion`。不得依据诊断版本 Header 拦截请求。
- **保持 Handler 瘦身**：Handler 只负责请求分发与响应，复杂业务逻辑放到 Service 层。

## 后端 Manager 生命周期

API 与 controller manager 共用进程信号 Context。缓存同步成功后才能启动 API；Manager 异常结束（包括失去领导权）时关闭 API 并快速退出。健康 Follower 在等待 Lease 时继续提供 API。

定时巡检与清理回调使用调度器 Context。正常退出会取消回调、停止派发，并最多等待十秒收尾。巡检记录使用独立的有界 Context 保存取消结果，并保留管理员设置的暂停状态。保留现有 Lease ID 和租约过期接管行为，不以主动释放 Lease 代替后台任务退出管理。

巡检与清理通过 PostgreSQL 事务级 advisory lock 互斥，持锁覆盖回调完成和结果持久化。旧调度器停止等待后，新调度器仍跳过持锁任务。启动保留巡检 Running，下一次取得任务锁的执行者再安全恢复；清理任务的历史状态规范化最多等待三秒，失败记录日志后继续加载调度。清理任务的锁标识需在升级中保持稳定。每个运行中的执行锁额外占用一个连接，连接池需为持锁和业务查询同时保留容量。

活动调度器启动时读取 CronJob 配置，随后每五秒轮询数据库，单次读取超时为三秒。只对 ID、类型、调度表达式、参数或暂停状态的变化应用差异；Running/Idle、时间戳和历史 EntryID 不重置定时器。Follower 的 API 更新只落库，活动调度器在自己的写入提交后还会立即本地应用。本地应用失败会记录日志，由同步机制或 Leader 接管恢复，不会把已提交的更新作为保存失败返回。同副本的写入与快照应用需串行，数据库 I/O 期间不持调度器互斥锁。读取失败保留原调度；单条非法配置移除其本地条目并持续重试，不阻塞其他任务。

排队中的回调先获取任务执行锁，再通过短行锁事务检查 ID、类型、表达式及暂停状态，读取本轮最新参数。过期或暂停的触发器不生成执行记录。配置写入在该准入点前后排序，业务在行锁事务外使用固定快照执行。暂停阻止后续准入，收尾保留暂停状态，但不会取消已准入的执行。新 Leader 开始调度前重新读取配置。恢复、修改表达式和接管均从刷新后的下一个计划时刻执行，不自动补跑错过的轮次；例如每天中午执行的任务在 12:00:03 才恢复调度，下一次为次日中午。`make test-cron-config` 使用 race detector 验证同步；提供 `CRATER_TEST_POSTGRES_DSN` 时还会验证真实 PostgreSQL 准入和回滚。

该保护依赖数据库持锁连接有效，且各后端版本共同遵守协议，不覆盖已提交的外部操作或 GPU 入队后的异步处理。EMIAS、GPU 分析队列与调度扩展器仍有独立的多副本限制。管理员排查步骤见 [Chart 配置指南](../website/content/docs/latest/admin/chart.mdx#领导选举与后端退出)。

`make test` 已包含 `make test-manager-lifecycle`，用 race detector 验证启动失败、API／Manager 联动退出、回调取消和有界等待。使用指向隔离测试数据库的 `CRATER_TEST_POSTGRES_DSN` 运行 `make test-patrol-locks`，验证争锁、退出超时、结果收尾、暂停以及子进程暂停恢复和崩溃。

验证真实 Lease 时，在 `backend/` 执行 `CRATER_TEST_KUBECONFIG=/path/to/test-kubeconfig make test-leader-election`。该可选入口编译 Linux 测试程序，在独立的 `crater-election-test-*` 命名空间中使用 Chart 渲染的选举权限和生产 Manager 工厂，验证正常租约过期、重新加入和续约失败，并在结束后删除命名空间。测试身份需有创建命名空间、Pod、Secret、Role 和 RoleBinding 的权限；ARM 节点可设置 `CRATER_TEST_ARCH=arm64`。同时提供从测试 Pod 可达的 `CRATER_TEST_POSTGRES_DSN` 时，还会验证旧回调在 Manager 结束后存活期间的真实 Lease 接管。

## 镜像构建提交

Dockerfile、Pip/Apt、Envd、快照与管理员构建在按完整目标镜像链接串行化的短事务内，同步创建 Initial 状态的 Kaniko 构建记录。导入记录按所属用户检查冲突；构建生成的镜像和活跃构建按目标地址检查跨用户占用。

事务提交后再请求 Kubernetes，Controller 更新同一条构建记录。正常提交成功后立即清空内部恢复参数；明确失败或取消后，无需等待恢复扫描即可重试。删除 Job 前先持久化取消意图，防止删除后的数据库故障导致恢复逻辑重新创建已取消的任务。正在前台删除的 Job 仍阻止目标复用，直到其依赖资源停止并删除完成。恢复逻辑每 15 秒只扫描未完成的提交，超时或重启后沿用固定 Job 名称。结果尚不明确的提交须核实外部状态后才能取消，不能仅凭一次未找到 Job 或经过一段时间就认定失败。

运行 `make test-image-build` 验证离线提交生命周期、用户隔离及迁移回滚。将 `CRATER_TEST_POSTGRES_DSN` 指向隔离的 PostgreSQL 16 测试数据库后，运行 `make test-image-build-postgres` 验证跨连接并发。后端 CI 已接入这两个入口。

运行更新后的后端前执行 `make migrate`，为 `kanikos` 添加可空的 `submission` JSONB 列。该列只保存内部恢复参数，不进入 API JSON 响应。部署期间暂停构建提交，直到所有后端副本都使用同步构建记录。

### 导入一致性与历史数据

导入、构建登记（包括快照）和构建发布使用同一套短时 PostgreSQL 目标事务。导入冲突按当前用户判断；该用户的 Initial 记录和活跃构建会阻止导入。导入与发布在目标锁内复用同一个检查后写入函数。Harbor、Kubernetes 调用位于事务外。

历史重复镜像和构建／导入重叠不会阻塞迁移或后端启动。升级与全新安装均不创建有效镜像唯一索引。已有元数据、构建关联、公开标志、共享授权和软删除记录保持原样。新的协调写入拒绝已占用的目标，不合并或删除历史记录。软删除镜像和已撤销授权保持删除状态。重新导入创建新的私有记录，不继承旧授权；构建发布重试识别已被删除的记录，不会重新创建。

管理员可以按需运行 `GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH=/path/to/config.yaml make check-image-targets` 检查历史冲突。该命令只读，存在有效重复记录或构建／导入重叠时返回非零；检查结果不作为迁移或启动的前置条件。JSON 报告包含元数据、实际公开可见性、有效授权和构建标识。只有完全相同的纯导入记录才给出建议保留 ID。任何清理都需要单独审阅的数据维护方案；不要直接合并共享名单或隐式授予构建配置读取权。

可空恢复列仍需执行 `make migrate`。部署期间暂停镜像变更和控制器发布写入，统一更新全部后端副本后再恢复写入。旧版本写入端和直接 SQL 不遵循目标锁，不能与新的协调写入混用。暂停数据库写入期间，已有构建 Job 可以继续运行。无需新增运行时配置。

## 作业模板兼容性

克隆作业依赖创建作业时保存的作业模板。当前模板 payload 是前端基于 `frontend/src/components/form/types.ts` metadata 生成的导入 / 导出 JSON（`version`、`type`、`data`），后端将它作为不透明 template 字符串保存。

修改作业创建配置字段、请求 / 响应结构或模板序列化方式时：

- 将作业模板 payload 视为带版本 schema。如果本次改动应阻断旧模板或旧导出配置继续导入 / 克隆，必须提升对应前端 `MetadataForm*` version，让阻断显式且有意。
- 如果旧模板仍应可用，必须在 `frontend/src/components/form/types.ts` 中补充“上一版本 -> 新版本”的前端迁移函数；之后更旧版本通过 `frontend/src/utils/form.ts` 的共享导入 helper 串联相邻版本迁移逐步升级。
- 保持模板创建、克隆 / 回放与公开 API 行为一致；payload 变化时同步更新 `swag` 注释和前端作业创建 / 克隆处理。
- 验证当前版本克隆 / 导入成功，受支持的废弃版本会被迁移，不支持的更早版本会被清晰阻断。

## 错误处理与安全

后端错误是面向用户的 API 契约的一部分。错误响应必须给前端和 CLI 足够的结构化事实，让用户知道哪里出了问题，也要给管理员留下稳定的排查依据。

- 将实现定义文件作为错误契约的实时参考：`backend/internal/bizerr/groups.go` 定义业务错误 group 和业务码；`backend/internal/resputil/handle.go` 定义这些 group 到 HTTP 状态码的映射；`backend/internal/resputil/response.go` 定义 `code` / `data` / `msg` 响应信封。前端生成常量来自 `frontend/src/services/generator.py` 和 `frontend/src/services/error_code.ts`。不要在文档中复制长错误码表；具体 code 只作为示例出现。
- 使用符合 `resputil.HandleError` 语义的 RESTful HTTP 状态码，不要把所有失败都压成 `500` 或旧的 `Error()` helper。示例：调用方输入非法属于 `400xx` group，状态或依赖冲突属于 `409xx`，平台或依赖故障属于 `5xx`。这些只是示例；选择或新增 code 前先查上面的定义文件。
- 新代码应返回 `bizerr` 错误并通过 `resputil.HandleError` 输出；`backend/internal/resputil/code.go` 仅保留为旧代码兼容入口。新增错误前先优先选择已有 `bizerr` group。
- 只有当前端、CLI 或外部调用方确实需要稳定的机器可读原因时，才在 `backend/internal/bizerr/groups.go` 中新增业务错误码。业务码所属 group 必须和 `resputil.HandleError` 选择的 HTTP 状态保持一致。
- 返回给客户端的错误信息必须是清晰、准确的英文。优先给出可行动的信息，说明具体非法字段、缺失资源、冲突状态、所需权限或不可用依赖。调用方可以据此修正时，不要返回 `failed`、`invalid` 这类泛化描述，也不要直接返回 Go 原始错误。
- 用户可见信息必须安全：不得包含密钥、Token、内网 IP、kubeconfig、SQL 片段、堆栈或私有基础设施细节。底层错误用 `bizerr.*.Wrap` 包装，让服务端日志保留 cause，同时保证 API 响应安全。
- 新增或修改 API 错误路径时，必须确认前端和 CLI 将如何展示。响应信封保持 `code`、`data`、`msg`；客户端可以直接展示 `msg`，并暴露 `http_status` / 业务 `code` 作为支持排查事实。如果页面需要特殊交互，说明处理哪个业务码以及原因。
- 严禁在 `backend/internal/storage/` 或 DAO 层拼接 SQL 字符串，必须使用参数化查询。
- 严禁硬编码密钥、Token、密码、内网 IP、kubeconfig 或生产凭据。

## 数据库变更

数据库结构变更使用 GORM + gormigrate + GORM Gen。

1. 修改 `dao/model/*.go` 中的模型结构体。
2. 在 `cmd/gorm-gen/models/migrate.go` 添加迁移项。
3. 迁移 ID 使用 `YYYYMMDDHHmm` 格式。
4. 同时实现 `Migrate` 与 `Rollback`。
5. 运行 `make migrate`。
6. 运行 `make curd` 重新生成 CRUD helper。
7. 将模型、迁移、生成代码和业务代码一起提交。

拉取代码后如果发现 `migrate.go` 更新，应运行 `make migrate`。全新数据库会由 `make migrate` 自动初始化；Helm 部署生产环境时通过 InitContainer 自动迁移。

详细流程见 [`cmd/gorm-gen/README.md`](./cmd/gorm-gen/README.md)。

## Storage Server

存储服务由同一后端 Go 模块中的 `cmd/storage-server/main.go` 构建。本地启动使用 `make run-storage`；只有需要验证或打包 storage server 二进制时才使用 `make build-storage`。

```bash
make run-storage
make build-storage
```

运行时环境变量：

- `CRATER_STORAGE_PORT`（优先，回退 `PORT`，默认 `7320`）
- `CRATER_STORAGE_ROOT`（优先，回退 `ROOTDIR`，默认 `/crater`）

本地调试可将这些变量写入 `backend/.debug.env` 后运行 `make run-storage`。如果 `make run-storage` 因所需配置、文件系统权限、Kubernetes 访问或管理员提供的设置不可用而失败，应停下来要求开发者检查环境，不要反复尝试。

## VSCode 调试

仓库根 `.vscode/launch.json` 提供「Backend Debug Server」配置。在根目录打开项目、设置断点、按 `F5` 选择该配置即可。其 `cwd` 是 `${workspaceFolder}/backend`，`program` 指向 `backend/cmd/crater/main.go`，并通过 `KUBECONFIG` 连接集群。

## 提交 Backend 改动前

- 提交前运行 `make test` 执行统一离线测试，或运行 `make pre-commit-check` 执行完整的 lint、docs 与测试检查；涉及 PostgreSQL 16 逻辑时可配置 `CRATER_TEST_POSTGRES_DSN` 并运行 `make test-postgres`。
- `make test` 统一覆盖全部离线 Go 测试包（含 SQLite 数据集分页、作业阶段查询、SSH/exec 访问权限、容器选择、用户环境、流式执行及浏览器 query-token/原生 Header 竞态测试）与 TensorBoard launcher Python 测试，无需数据库或集群。
- 后端 Agent / LLM 相关测试文件须在首行声明 `//go:build agent`，以在编译期与默认的 `make test`、`make pre-commit-check` 和后端 PR CI 彻底隔离（不依赖测试函数命名前缀）；如需运行，请显式传入 `-tags=agent`（如 `make test-agent-tools`、`make test-agent-job-submission`、`make test-llm-config-audit`、`make test-agent-audit-postgres`）。
- 如果 API 行为变化，确认 `swag` 注释、前端调用、CLI 行为和错误展示已对齐。
- 如果 CLI 所用 API 变化，记录 `APIVersion` 与 `MinSupportedCLIAPIVersion` 是否调整及原因。
- 如果作业模板 payload 变化，确认版本和兼容性决策。
- 如果数据库结构变化，包含迁移和生成代码。
- 记录实际检查和开发者人工验证，供 PR 描述使用。
