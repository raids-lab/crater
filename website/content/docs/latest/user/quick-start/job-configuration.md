---
title: 作业配置参考
description: 了解 Crater 作业的资源、镜像、节点调度、账户、环境变量、启动命令、存储挂载与端口转发配置。
audience: user
keywords:
  - Crater
  - 作业配置
  - 资源配额
  - 存储挂载
  - 环境变量
  - 节点选择
  - 端口转发
related:
  - ./interactive.md
  - ./batchprocess.md
  - ./pytorch-ddp.md
  - ./tensorflow-ps.md
  - ./job-lifecycle.md
  - ../toolbox/tensorboard-panels.md
  - ../toolbox/external-access/ingress-rule.md
---

本页汇总 Crater 作业表单与 CLI 创建命令中的通用配置项。使用 CLI 创建作业或检查环境时，请结合 [Crater CLI 使用指南](../toolbox/cli.md) 阅读。

## 资源规格与副本数

每个资源配置块表示 **单个 Pod** 的请求量。分布式作业的各角色副本数 `replicas` 均为大于等于 `1` 的整数（默认 `1`），单机或交互式作业的副本数固定为 `1`。

| 配置项 | Web 默认值与规则 | CLI 规则 | 说明 |
| --- | --- | --- | --- |
| CPU | 默认 `1` 核；`>= 0` 的整数 | 允许小数（如 `0.5`、`2`） | 选 `0` 不代表不限配额 |
| 内存 | 默认 `2` GiB；`>= 0` 的整数 | Kubernetes 容量格式（如 `4Gi`） | 选 `0` 不代表不限配额 |
| GPU 数量 | 默认 `0`（禁用） | 非负整数（默认 `0`） | `> 0` 时必须选择集群已公布的 GPU 资源名 |
| vGPU | 默认关闭 | 仅在支持扩展资源时通过请求体配置 | 数量与单位由集群已安装的设备插件决定，无固定通用比例或显存单位 |
| RDMA | 默认关闭 | 通过 `--file` 中的资源请求指定 | 开启后每个 Pod 请求 `1` 个所选网络资源 |

- **GPU 资源名**：不同集群提供的加速卡资源名不同，请先通过 Web 下拉列表或 `crater resource ls` 查看当前可用资源名，不要假定所有站点都存在某一种型号（如 `nvidia.com/a100`）。
- **Web 表单的 RDMA 与 vGPU 生效条件**：只有同时选定 GPU 型号且 `gpu.count > 0` 时，提交配置才会包含 RDMA 或 vGPU 请求。勾选 RDMA 只申请网络资源，不会自动注入 NCCL 通信环境变量，仍需节点硬件、设备插件和容器镜像内的通信库匹配。
- **总资源计算示例**：若分布式作业包含 `master`（1 副本 × 2 CPU / 4 GiB / 1 GPU）与 `worker`（2 副本 × 4 CPU / 8 GiB / 1 GPU），总请求量为 `10 CPU / 20 GiB / 3 GPU`。

## 容器镜像

导入镜像链接时，Crater 从仓库识别支持的 Linux 架构。列表中的**架构**筛选用于查找镜像。提交作业时，平台重新核验镜像，将可用架构与节点约束取交集，并为本次运行固定镜像 digest。模板保留原引用。使用 tag 克隆时会跟随该 tag 的当前位置。要复现同一镜像，请在模板中使用 digest。

历史 Jupyter 快照没有架构记录，或同一地址存在不同架构记录时，仍可选择镜像。平台会在提交时核验，选择镜像不会改写其他人的登记。新快照构建完成后会自动识别架构，读取失败时保留源节点的架构提示（如有）。

如果仓库拒绝匿名读取根引用（401/403），Crater 保留原地址，由 Kubernetes 使用已有拉取凭据（如 `imagePullSecrets`）。此时架构未经仓库核验。平台优先采用作业中的架构提示，其次参考本人登记，再参考可见的共享登记。若同一优先级的记录互相冲突，请在作业表单中选择架构或通过 CLI 指定 `--arch`。完全没有信息时默认使用 AMD64。节点约束仍然生效。超时、限流或子清单读取失败时，需解决相应错误后再提交。

## 目标节点控制

目标节点控制默认关闭。开启后，所选节点列表会转换为基于 `kubernetes.io/hostname` 的强制亲和性约束（`In` 白名单或 `NotIn` 黑名单），开启时节点列表不能为空。

目标节点控制不会绕过资源规格、GPU 型号、镜像架构或账户配额限制。如果作业在提交阶段触发准入失败（基于当前节点状态与约束的资源可放置性检查未通过）、单作业申请量超过当前队列配置的个人队内上限（仅当管理员启用队内配额且为当前队列配置了有效限额时检查），或存储配额校验失败，系统会**直接拒绝创建作业**；通过提交校验进入队列的作业，若节点或资源暂不满足，才会处于排队或 `Pending` 状态。调度与状态排查详见[作业生命周期](./job-lifecycle.md)，也可通过 CLI 查看作业列表、排队状态与事件（`crater job ls`、`crater job queue --mine`、`crater job events JOB`），再检查镜像与 Pod 日志。

## 账户与调度队列

Crater 中的**账户（Account）**指调度队列和计费归属上下文，而非登录用户名；详见[用户与账户](./user-account.mdx)。提交作业前请确认当前所选账户、队列配额以及集群可用资源。

## 环境变量与 TensorBoard 日志目录

- **普通环境变量（`envs`）**：Web 表单中键值均不能为空，默认为空列表 `[]`；在分布式作业中会在所有角色间共享。
- **变量引用与顺序语义**：`envs` 会写入容器 Pod 的 `env` 列表。Kubernetes 支持在 `env[].value` 中使用 `$(VAR_NAME)` 引用**此前已定义**的环境变量（依赖排列顺序）；容器启动命令由 shell 执行时使用 `$VAR_NAME` 进行运行时展开。例如，先定义 `TRAIN_ROOT=/workspace`，再在其后定义 `OUTPUT_DIR=$(TRAIN_ROOT)/output`，容器内 `OUTPUT_DIR` 会展开为 `/workspace/output`。不要在共享模板中写入个人密钥或 Token。
- **系统保留字段**：后端 `GenerateEnvs` 会在用户自定义 `envs` 列表**之后**追加身份变量 `NB_USER`、`NB_GID`、`NB_UID`，因此用户列表中靠前的环境变量不能通过 `$(NB_USER)` 引用身份变量。PyTorch 插件会为 Pod 注入 `MASTER_ADDR`、`MASTER_PORT`、`RANK`、`WORLD_SIZE`。请勿在自定义环境变量中覆盖这些保留变量。
- **TensorBoard 目录**：Web 表单提供专用的 `tensorboardLogDir` 字段（须填写绝对路径或留空）。留空时，前端会自动生成默认路径并写入 `envs` 的 `TENSORBOARD_LOGDIR`：WebIDE 为 `/home/<用户名>/workspace/tensorboard-runs/__CRATER_JOB_NAME__`，其余作业（Jupyter、自定义、PyTorch DDP、TensorFlow PS）为 `/home/<用户名>/tensorboard-runs/__CRATER_JOB_NAME__`。后端仅负责将 `__CRATER_JOB_NAME__` 替换为实际生成的唯一作业名，**不会解析相对路径**。CLI 与 API 没有独立的 `tensorboardLogDir` 字段，需直接通过 `envs` 提交 `TENSORBOARD_LOGDIR`。训练代码必须向该目录写入真实 event 文件；修改存储挂载后，请核对日志路径仍位于持久化挂载目录内。创建与查看规则见 [TensorBoard 面板](../toolbox/tensorboard-panels.md)。

## Shell、启动命令与工作目录

| 作业入口 | 默认 `shell` | 默认 `workingDir` | 默认 `command` |
| --- | --- | --- | --- |
| Web 单机自定义（Custom） | `/crater-start.sh` | `/home/<用户名>` | 空（保留镜像默认启动命令） |
| CLI `crater job create custom` | `sh` | `/workspace` | 空（继承镜像默认命令） |
| Web 分布式（PyTorch / TensorFlow） | 未设置（有命令时后端默认 `sh`） | 未设置 | 未设置 |

Web 单机自定义表单的 **Shell** 下拉选项与执行身份对应关系如下：

| 界面显示名称 | 提交值（`shell`） | 容器内执行身份 | 说明 |
| --- | --- | --- | --- |
| `bash`（`普通用户` 标签，默认） | `/crater-start.sh` | `NB_USER` | 通过启动包装脚本切换至普通用户，按 `/bin/zsh`、`/bin/bash`、`/bin/sh` 顺序选择可用 shell |
| `bash`（`ROOT 用户` 标签） | `bash` | `root`（`RunAsUser: 0`） | 直接以 `["bash", "-c", command]` 执行 |
| `sh`（`ROOT 用户` 标签） | `sh` | `root`（`RunAsUser: 0`） | 直接以 `["sh", "-c", command]` 执行 |

- **执行规则**：容器默认以 `RunAsUser: 0` / `RunAsGroup: 0` 创建。当 `command` 非空时，容器按 `[shell, -c, command]` 启动；若提交时省略 `shell`，后端默认使用 `sh`。当 `command` 为空时，沿用容器镜像自身的 `ENTRYPOINT` / `CMD`。
- **启动包装脚本**：Web 单机自定义作业选择普通用户模式时，通过平台挂载的 `/crater-start.sh` 准备 `NB_USER` 环境并执行命令，其镜像须具备 `/bin/bash`、`groupadd`/`useradd`、`sudo` 及目标 shell。选择 ROOT 用户、分布式作业或使用 CLI 默认参数时，容器直接运行对应 shell。
- **命令示例与分隔符**：在 Web **启动命令** 输入框中请直接填写命令文本，不要将整段输入套上外层引号。假设将个人目录 `user/project` 挂载到 `/workspace`，并将工作目录设为 `/workspace`，启动命令可直接写为：

```bash
python train.py --output-dir /workspace/output
```

如需在命令中切换目录，使用 `cd /workspace && python train.py`。命令行支持多行脚本和 `#` 注释；使用 `&&` 会在前一步失败时立即停止，而 `;` 会在前一步失败后继续执行后续命令。

## 存储挂载

不同作业入口的默认挂载与工作目录不同，最终持久化范围**以作业实际生效的挂载路径为准**：

| 作业类型 | 默认存储挂载（`subPath` -> 容器路径） | 默认 `workingDir` | 说明 |
| --- | --- | --- | --- |
| WebIDE | `user` -> `/home/<用户名>/workspace`<br/>`user/.ssh` -> `/home/<用户名>/.ssh` | `/home/<用户名>` | `HOME` 根目录 `/home/<用户名>` 本身未整体挂载，持久化需写入 `workspace` 等挂载目录 |
| Jupyter / 单机自定义（Custom） | `user` -> `/home/<用户名>` | `/home/<用户名>` | 整个个人空间挂载到用户主目录 |
| PyTorch DDP / TensorFlow PS | `user` -> `/home/<用户名>` | 未设置 | 各角色共享该挂载，可按需调整挂载与工作目录 |

挂载路径必须为绝对路径，不能包含 `..` 或 `//`，不能挂载到 `/`（根目录），且规范化后的容器内挂载点不能重复。

- **挂载类型**：工作区目录挂载（`type: 1`，按 `subPath` 挂载）与数据集挂载（`type: 2`，按数据集 ID 挂载）。共享目录的访问与写入权限由平台统一校验。
- **数据持久性**：只有写入持久化挂载路径的数据才会在作业结束或删除后保留。容器根文件系统以及未挂载路径（例如未挂载 `HOME` 根目录时的 `/home/<用户名>` 顶层文件或 `/tmp`）中的数据均不会自动保留。
- **配额校验**：仅当集群启用存储配额检查且作业配置了至少一条存储挂载时，后端才校验个人存储配额；未启用配额或挂载列表为空时跳过检查。校验失败或已超额会阻止作业创建。

## 端口转发与外部访问

端口转发规则（`forwards`）默认为空列表 `[]`。每条规则的名称为 1–20 位小写 ASCII 字母，端口范围为 `1–65535`，且容器内服务必须监听 `0.0.0.0` 及目标端口（例如 `web:8080`）。

仅在容器内监听端口不会自动对外暴露 Ingress 访问入口，详细配置方法见 [Ingress 访问规则](../toolbox/external-access/ingress-rule.md)。对外开放 Web 服务时，请同时考虑服务自身的访问认证控制。
