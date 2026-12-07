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

镜像地址为必填项。若镜像支持多架构，可在前端选择架构以约束 Pod 调度节点。为保证实验可复现，建议在镜像地址中使用固定 tag 或 digest，避免长期依赖浮动标签。

## 目标节点控制

目标节点控制默认关闭。开启后，所选节点列表会转换为基于 `kubernetes.io/hostname` 的强制亲和性约束（`In` 白名单或 `NotIn` 黑名单），开启时节点列表不能为空。

目标节点控制不会绕过资源规格、GPU 型号、镜像架构或账户配额限制；条件冲突时作业会停留在排队或 Pending 状态。排查时可先查看作业列表、排队状态与事件（`crater job ls`、`crater job queue --mine`、`crater job events JOB`），再检查镜像与 Pod 日志。

## 账户与调度队列

Crater 中的**账户（Account）**指调度队列和计费归属上下文，而非登录用户名；详见[用户与账户](./user-account.mdx)。提交作业前请确认当前所选账户、队列配额以及集群可用资源。

## 环境变量与 TensorBoard 日志目录

- **普通环境变量（`envs`）**：Web 表单中键值均不能为空，默认为空列表 `[]`；在分布式作业中会在所有角色间共享。示例：`OMP_NUM_THREADS=4`。
- **字面量语义**：表单中的环境变量按字面字符串写入容器，不会在提交时展开；变量展开需要由容器内的 shell 在运行时完成。不要在共享模板中写入个人密钥或 Token。
- **系统保留字段**：平台注入身份变量 `NB_USER`、`NB_UID`、`NB_GID`；PyTorch 插件注入 `MASTER_ADDR`、`MASTER_PORT`、`RANK`、`WORLD_SIZE`。请勿在自定义环境变量中覆盖。
- **TensorBoard 目录**：请使用专用字段 `tensorboardLogDir` 指定日志目录，后端会注入 `TENSORBOARD_LOGDIR` 并解析相对路径；创建与查看规则见 [TensorBoard 面板](../toolbox/tensorboard-panels.md)。

## Shell、启动命令与工作目录

| 作业入口 | 默认 `shell` | 默认 `workingDir` | 默认 `command` |
| --- | --- | --- | --- |
| Web 单机自定义（Custom） | `/crater-start.sh` | `/home/<用户名>` | 空（保留镜像默认启动命令） |
| CLI `crater job create custom` | `sh` | `/workspace` | 空（不继承 Web 默认值） |
| Web 分布式（PyTorch / TensorFlow） | 未设置（有命令时后端默认 `sh`） | 未设置 | 未设置 |

- **执行规则**：当 `command` 非空时，容器按 `[shell, -c, command]` 启动；若提交时省略 `shell`，后端默认使用 `sh`。当 `command` 为空时，保留容器镜像自身的启动命令。
- **启动包装脚本**：`/crater-start.sh` 是平台挂载的启动包装脚本，并非所有作业都会使用它；自定义镜像若需配合平台启动流程，须自行具备所需的 shell、基础工具与用户环境支持。
- **命令示例与分隔符**：假设将个人目录 `user/project` 挂载到 `/workspace`，并将工作目录设为 `/workspace`，启动命令可直接写为：

```bash
python train.py --output-dir /workspace/output
```

如需在命令中切换目录，使用 `cd /workspace && python train.py`。命令行支持多行脚本和 `#` 注释；使用 `&&` 会在前一步失败时立即停止，而 `;` 会在前一步失败后继续执行后续命令。

## 存储挂载

Web 表单默认将用户个人空间挂载到 `/home/<用户名>`。挂载路径必须为绝对路径，不能包含 `..` 或 `//`，不能挂载到 `/`，且规范化后的容器内挂载点不能重复。

- **挂载类型**：工作区目录挂载（`type: 1`，按 `subPath` 挂载）与数据集挂载（`type: 2`，按数据集 ID 挂载）。共享目录的访问与写入权限由平台统一校验。
- **数据持久性**：只有写入持久化挂载路径的数据才会在作业结束或删除后保留。容器根文件系统不会自动持久化，镜像新层或 `/tmp` 等容器临时文件也不会自动同步到共享存储。
- **配额校验**：不配置任何存储挂载时，系统会跳过存储配额检查；配置了存储挂载时，配额超限或查询失败会阻止作业提交。

## 端口转发与外部访问

端口转发规则（`forwards`）默认为空列表 `[]`。每条规则的名称为 1–20 位小写 ASCII 字母，端口范围为 `1–65535`，且容器内服务必须监听 `0.0.0.0` 及目标端口（例如 `web:8080`）。

仅在容器内监听端口不会自动对外暴露 Ingress 访问入口，详细配置方法见 [Ingress 访问规则](../toolbox/external-access/ingress-rule.md)。对外开放 Web 服务时，请同时考虑服务自身的访问认证控制。
