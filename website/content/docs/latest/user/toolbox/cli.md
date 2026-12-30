---
title: Crater CLI 使用指南
description: 安装并登录 Crater CLI，了解版本兼容、JSON 与退出码契约、External Agent Skills、CPU/GPU 作业提交与 exec/SSH 连接。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - crater skills
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI（`@raids-lab/crater-cli`）用于通过命令行登录平台、切换调度账户、提交与排查作业、读写远端文件以及进入运行中容器。完整命令契约与参数说明以 [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) 为准。

## 安装与平台包机制

`@raids-lab/crater-cli` 入口包通过带 `os` / `cpu` 约束的可选平台依赖（`@raids-lab/crater-cli-{linux,darwin,win32}-{x64,arm64}`）安装当前系统原生二进制，对外命令名仍为 `crater`。安装时不要传入 `--no-optional` 或 `--omit=optional`；Windows 支持当前为实验性。

```bash
# 安装 npm latest 标签（当前发布为 1.4.5）
npm install -g @raids-lab/crater-cli

# 对接指定已发布集群版本时建议显式锁定包版本，例如：
npm install -g @raids-lab/crater-cli@1.4.5
```

使用未发布的 `main` 开发版后端能力（如 `crater user fields`、`crater job queue`）时，需在仓库 `cli/` 目录从源码构建开发版二进制。

## 产品版本、API 版本与兼容性诊断

`crater` 区分**产品版本**与 **API 契约版本**：

* **产品版本**：由 `crater --version` 或 `crater version --json` 输出（发布版为 `1.4.5` 等 SemVer，源码开发构建默认为 `dev`）。
* **API 版本**：整型契约号，用于标识 CLI 与后端之间的接口约定，与 URL 中的 `/api/v1` 无关。当前 `main` 分支中：
  * **CLI**：API 版本 `14`，最低支持后端 API `14`。
  * **后端**：API 版本 `14`，最低支持 CLI API `14`。

LDAP 按学工号匹配已有账号时，平台用户名可能与登录名不同。v13 CLI 保存登录名，v14 CLI 保存后端返回的实际用户名。因此 v13 CLI 连接 v14 后端时，`crater compatibility` 会提示 CLI 版本过旧。

普通业务命令在请求头携带 `User-Agent` 与 `X-Crater-API-Version` 供诊断使用，**不会**自动执行握手或被后端全局拦截。需要显式排查版本匹配时运行 `crater compatibility`（无需登录凭据；无当前激活身份时通过 `--platform <URL>` 指定）：

```bash
crater version --json
crater auth login --platform https://crater.example.com --mode ldap
crater compatibility
crater compatibility --platform https://crater.example.com --json
```

* 兼容时退出码为 `0`；任一方低于对方最低要求，或旧后端未提供 `/api/cli/compatibility`（返回 HTTP 404）时，返回 `api_error`（`ERR_API_VERSION_MISMATCH`），**退出码为 `4`**；未登录且未传 `--platform` 返回 `usage_error`，退出码 `2`。
* 兼容性不匹配时，不依赖差异接口的命令仍可执行；涉及新增或变更契约的命令（例如 API 14 的 `crater auth login --mode browser`、API 13 的工单排序）才可能失败或行为受限。

## 登录身份、账户上下文与自动化契约

### 在无浏览器的服务器上登录 CLI

使用单点登录时，请将下面的地址换成集群的 HTTPS 地址。即使运行 CLI 的服务器没有浏览器，也可以在另一台设备上完成授权。

```bash
crater auth login --platform https://crater.example.edu --mode browser
```

扫描二维码或打开终端中的链接。登录后核对页面上的账号和终端短码，在五分钟内确认授权。扫码本身不会授权。只批准自己发起的请求。

### 认证与账户切换

* **登录身份（`auth`）**：以 `(platform_url, username, method)` 三元组保存在本地 `state.json`（权限 `0600`），`method` 支持 `ldap`（默认）、`normal` 和 `browser`。`crater auth ls --json` 会过滤 `token` 与 `refresh_token`，访问令牌过期时由 CLI 使用 `refresh_token` 自动续期。不要把密码、token 或 `state.json` 发到聊天或明文命令行历史中。
* **账户上下文（`account`）**：决定调度队列与计费归属。`crater account use NAME` 必须传入 `crater account ls` 返回的精确 `name`（不可用昵称或数字 ID），并更新当前登录身份的凭据上下文：

```bash
crater account ls
crater account current --json
crater account use NAME
```

### JSON 输出、标准流与退出码

* **`--json`**：强制开启 `--no-interactive`，可放在 `--` 前任意位置；成功结果以格式化 JSON（`{"status":"OK","data":{...}}`）写到 `stdout`，错误以 `{"category":"...","code":"...","message":"...","context":{...}}` 写到 `stderr`。
* **退出码**：`0` 成功；`1` 非结构化执行错误；`2` `usage_error`（缺参、非法参数、本地 `ERR_NOT_FOUND` 缺凭据）；`3` `cancelled`（结构化用户取消）；`4` `api_error`（HTTP 4xx/5xx、网络失败、`compatibility` 不兼容、或 `job exec` 远端命令非零退出 `ERR_REMOTE_COMMAND_FAILED`，远端退出码在 `context.exit_code`）；`5` `system_error`（本地配置/读写、JSON 编码、`job exec` 捕获输出超过 16 MiB、OpenSSH 非零退出）。

## External Agent 与 CLI Skills

将外部 AI Agent（如 Claude Code、Codex）接入 Crater 时，建议安装仓库内置的 [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills)：

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/cli -l
npx skills add https://github.com/raids-lab/crater/tree/main/cli -g --all
```

常用高频操作规范（完整规则以 `cli/skills/` 下对应 `SKILL.md` 为准）：

* 调用前先读取 `crater-cli-shared`，自动化读取统一加 `--json --no-interactive`，只从 `stdout` 解析 `data.*`，从 `stderr` 解析 `category`、`code` 与 `context`。
* 列表命令默认分页为第 `1` 页、每页 `15` 条，根据 `data.pagination.total` 判断翻页，仅在明确需要全量数据时使用 `--all-pages`。
* `crater-cli-auth` 区分平台/用户切换（`auth switch`）与调度账户切换（`account use`）；涉及登录、登出、删除或创建/停止作业等变更操作前先确认用户意图，不静默追加 `--yes`。
* `crater-cli-job` 优先用 `crater job queue --mine --json`、`crater job get JOB --json` 与 `crater job events JOB --json` 诊断排队与运行状态；管理员命令统一放在 `crater admin ...` 下，不使用 `--admin`。

## 常见任务与作业提交

| 任务场景 | 常用命令 | 说明 |
| --- | --- | --- |
| 排队与作业详情 | `crater job queue --mine`、`crater job get JOB`、`crater job pods JOB`、`crater job events JOB`、`crater job logs JOB` | `JOB` 为 `crater job ls` 返回的平台作业名 |
| 提交单机与交互作业 | `crater job create custom`、`crater job create jupyter\|webide` | 支持 CLI 参数或 `--file <json>` |
| 提交分布式作业 | `crater job create pytorch --file <json>`、`crater job create tensorflow --file <json>` | `--file` 消费后端请求 JSON，不可直接传入 Web 模板信封 |
| 读写远端文件 | `crater file ls [remote-path]`、`crater file mkdir <remote-path>`、`crater file upload <local-file> <remote-path>`、`crater file download <remote-file> [local-path]` | 远端逻辑根仅限 `user`、`public`、`account`；`upload` 不会自动创建父目录 |
| 模型与数据集下载 | `crater download create`、`crater download model <NAME>`、`crater download dataset <NAME>`、`crater download ls`、`crater download logs <ID>` | 下载在平台侧执行 |
| 镜像、资源与工单 | `crater image ls --available`、`crater resource ls --with-vendor-domain`、`crater order ls`、`crater template ls` | `crater user fields` 查询当前启用的用户扩展字段 |

### CPU 与 GPU 自定义训练作业示例

以下示例演示上传脚本并提交单机训练作业（需提前替换为当前账户可访问的镜像；CLI 与 Web 默认值差异见[作业配置参考](../quick-start/job-configuration.md)）。`crater file upload` 要求目标父目录已存在：

```bash
crater file ls user
crater file mkdir user/project
crater file upload ./train.py user/project/train.py

# CPU 作业示例
crater job create custom \
  --name cpu-training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

提交 GPU（或加速卡）作业时，先查询当前集群实际可用的 GPU 资源名与节点空闲情况，再将示例中的 `GPU_RESOURCE_NAME` 替换为 `crater resource ls` 所列的 `name`（未指定 `--gpu-resource` 时 CLI 默认为 `nvidia.com/gpu`）：

```bash
crater resource ls --with-vendor-domain
crater node ls --gpu nvidia --gpu-available

crater job create custom \
  --name gpu-training \
  --image IMAGE \
  --cpu 4 \
  --memory 16Gi \
  --gpu 1 \
  --gpu-resource GPU_RESOURCE_NAME \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

提交后使用返回的平台作业名跟进状态与日志：

```bash
crater job ls
crater job logs JOB
```

## 连接运行中作业（`exec` 与 `ssh`）

以下命令中的 `JOB` 为平台作业名。`job exec` 通过平台 WebSocket 转发到容器，不依赖节点架构、加速卡类型、本地 kubectl 或容器 SSH 服务（普通用户需 API v7，管理员 `crater admin job exec JOB` 需 API v10）：

```bash
# 进入交互式登录 shell（无命令时自动分配 TTY）
crater job exec JOB

# 执行非交互命令与管道脚本（参数放在 -- 后）
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB --json --no-interactive -- python -V
crater job exec JOB --env-mode container -- env
```

* `--env-mode` 默认为 `user`（先探测用户登录 shell 导出环境，上限 10 秒 / 1 MiB）；若用户启动脚本阻塞可切换 `--env-mode container`。
* `job exec` 优先使用 `NB_USER`，未设置时使用容器当前用户；在 WebIDE/Jupyter 作业中新建独立进程，需指定 Conda 环境时显式运行 `conda run -n myenv python ...`。
* 使用本机 SSH 时先按 [SSH 连接指南](./ssh/ssh-func.md) 配置容器 `sshd` 与公钥，再执行 `crater job ssh JOB` 或 `crater job ssh JOB --connect [--identity-file FILE] [--user USER]`。SSH 支持管理员访问，`job exec` 要求本人在当前账户拥有作业（管理员跨用户进入请使用 `crater admin job exec JOB`）。
