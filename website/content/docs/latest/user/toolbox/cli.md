---
title: Crater CLI 使用指南
description: 安装并登录 Crater CLI，按任务提交与排查作业、管理远端文件、连接作业 shell 与 SSH。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI（`@raids-lab/crater-cli`）用于通过命令行登录平台、切换调度账户、提交与排查作业、读写远端文件以及进入运行中容器。完整命令契约与参数说明以 [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) 为准。

## 安装、登录与环境检查

```bash
npm install -g @raids-lab/crater-cli
crater version
crater auth login --platform https://crater.example.com --mode normal
crater compatibility
```

`crater auth login` 在未传入 `--username` / `--password` 时会按交互提示完成登录（认证模式可选 `normal` 或 `ldap`）。如需切换当前调度账户或检查集群资源与排队状态，可运行：

```bash
crater account ls
crater account current
crater account use NAME
crater job ls
crater job queue --mine
crater node ls
crater resource ls
```

`crater account use NAME` 需传入 `crater account ls` 返回的精确 `name`，而非昵称或数字 ID。普通用户命令位于资源域下（如 `crater job ...`、`crater image ...`）；平台管理员命令统一放在 `crater admin ...` 下，不使用 `--admin` 切换。

## 常见任务速查

| 任务场景 | 常用命令 | 说明 |
| --- | --- | --- |
| 查看排队与详情 | `crater job get JOB`、`crater job pods JOB`、`crater job events JOB`、`crater job logs JOB` | `JOB` 为 `crater job ls` 返回的平台作业名 |
| 提交单机与交互作业 | `crater job create custom`、`crater job create jupyter\|webide` | 常用字段可通过参数构造，也支持 `--file <json>` |
| 提交分布式作业 | `crater job create pytorch --file <json>`、`crater job create tensorflow --file <json>` | `--file` 消费**后端请求 JSON**，不可直接传入 Web 模板信封 |
| 读写远端文件 | `crater file ls [remote-path]`、`crater file upload <local-file> <remote-path>`、`crater file download <remote-file> [local-path]` | 远端逻辑根仅限 `user`、`public`、`account` |
| 模型与数据集下载 | `crater download create`、`crater download model <NAME>`、`crater download dataset <NAME>`、`crater download ls`、`crater download logs <ID>` | 下载在平台侧执行，不直接拉取到本机 |
| 镜像与构建查询 | `crater image ls`、`crater image build ls` | 用 `crater image ls --available` 查看提交作业可用的镜像 |
| 工单与模板查询 | `crater order ls`、`crater order get <ID>`、`crater template ls`、`crater template get <ID>` | 查看申请工单与已保存模板详情 |

### 提交与跟踪自定义训练作业

以下示例演示通过 CLI 提交单机训练作业（需提前替换为当前账户可访问的镜像与已存在的远端目录；CLI 与 Web 默认值差异见[作业配置参考](../quick-start/job-configuration.md)）：

```bash
crater file ls user
crater file upload ./train.py user/project/train.py
crater job create custom \
  --name training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

提交后使用返回结果中的平台作业名跟进状态与输出日志：

```bash
crater job ls
crater job logs JOB
```

提交分布式作业时，`crater job create pytorch --file <json>` 与 `crater job create tensorflow --file <json>` 需使用与后端请求 DTO 对齐的 JSON 文件，不能直接传入从 Web 导出的 `{version, type, data}` 模板信封。

---

登录 Crater CLI 后，先用 `crater job ls` 确认平台作业名，再连接自己的运行中作业。以下命令中的 `JOB` 为平台作业名。命令适用于纯 CPU、国产加速卡和其他平台支持的节点；`job exec` 需要支持该功能的后端（API v7），无需本机 kubectl、kubeconfig 或容器 SSH 服务。

## 进入用户 shell

在本机终端执行：

```bash
crater job exec JOB
```

CLI 自动转发输入、分配终端并同步终端尺寸，使用任务用户自己的 HOME 和交互式登录 shell。退出后恢复本机终端。多 Pod 或多容器作业需通过 `--pod POD`、`--container CONTAINER` 选择目标，可先用 `crater job pods JOB` 查看。

## 执行命令和脚本

```bash
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB -it -- python
crater job exec JOB --json --no-interactive -- python -V
```

命令及参数放在 `--` 后，参数边界原样保留。需要管道、变量展开或重定向时，明确使用 `-- sh -c '...'`。`-i` 转发标准输入；`-t` 分配终端，要求同时使用 `-i` 且本机输入输出均为终端，与 `--json`、`--no-interactive` 互斥。

普通模式流式输出 stdout 和 stderr；TTY 模式合并两者。JSON 成功结果位于 `data.exec`，包含目标、stdout、stderr 和 `exit_code`，输出总量上限为 16 MiB。大文件或二进制输出可使用普通模式重定向。远端命令非零退出时 CLI 返回退出码 4，远端状态保存在错误的 `context.exit_code` 中。

## 用户环境

Exec 优先使用容器的 `NB_USER`，未设置时使用容器当前用户。HOME 和 shell 来自容器账户信息，启动配置按所选 shell 的规则加载。

Exec 使用容器环境和任务用户的 shell 配置。命令所需的变量可在容器环境或 shell 启动文件中设置。普通命令优先使用容器工作目录，不可访问时回到 HOME。交互 shell 从 HOME 开始。

非 TTY 命令默认先探测用户 shell 导出的环境（最多 10 秒、1 MiB），忽略启动提示后执行原始参数。如果用户配置阻塞或只需容器环境，可执行：

```bash
crater job exec JOB --env-mode container -- env
```

此模式仍使用任务用户和 HOME。别名和 shell 函数需要显式调用对应 shell。自定义镜像若绕过平台启动脚本，需在镜像或作业启动阶段准备好任务用户；镜像还需具备 `/bin/sh`、`env -0`、dd/wc 等基础工具，跨用户执行需要 runuser、sudo 或 su。缺失用户或无法切换身份会报错。

## WebIDE 和 Jupyter 作业

`job exec` 在同一作业容器中新建进程，WebIDE、Jupyter 服务和已有 Notebook 继续运行。它使用任务用户环境，不读取 WebIDE 当前选择的 Python 解释器，也不附着到 Notebook kernel。若需要指定的 Conda 环境或解释器，可明确选择：

```bash
crater job exec JOB -- conda run -n myenv python script.py
crater job exec JOB -- /opt/conda/envs/myenv/bin/python script.py
```

## 平台管理员进入作业

平台管理员可从 `crater admin job ls` 查到作业名，使用 `crater admin job exec JOB` 打开交互式 shell，或用 `crater admin job exec JOB -- COMMAND` 执行命令。命令使用当前登录账号，支持 `job exec` 的目标选择和输出选项，需要后端 API v10。

## 使用本机 SSH

先按 [SSH 连接指南](./ssh/ssh-func.md) 配置容器 SSH 服务和公钥，再执行：

```bash
crater job ssh JOB
crater job ssh JOB --connect
crater job ssh JOB --connect --identity-file ~/.ssh/id_ed25519
crater job ssh JOB --connect --user USER
```

`job ssh` 输出连接地址。使用 `--connect` 时，本机 OpenSSH 按本机配置和主机密钥校验规则登录。默认使用当前平台登录用户名，容器账户不同时用 `--user` 指定，也可用 `--identity-file` 选择私钥。交互连接需要本机终端。

如果镜像允许 SSH 密码认证，而你既没有可用密钥也没有容器密码，先用 `crater job exec JOB` 进入容器，再执行 `sudo passwd "$(id -un)"`，按终端提示输入密码。root 可直接运行 `passwd`。Exec 无需容器密码，设置密码需要 root 或可用的 sudo。此密码属于容器用户，与平台 LDAP 密码独立。随后用 `crater job ssh JOB --connect` 登录，按需指定 `--user`。

SSH 保留平台管理员访问作业的权限，普通用户限当前账户中自己的作业；`job exec` 始终要求本人在当前账户拥有作业。SSH 自动选择作业主容器，Pod 中注入的 sidecar 不改变该目标。
