---
title: PyTorch DDP 分布式训练
description: 在 Crater 中使用 Volcano pytorch 插件配置并提交 PyTorch 分布式数据并行训练作业。
audience: user
keywords:
  - Crater
  - PyTorch
  - DDP
  - torchrun
  - 分布式训练
related:
  - ./job-configuration.md
  - ./batchprocess.md
  - ./tensorflow-ps.md
  - ../toolbox/cli.md
---

Crater 的 PyTorch 作业基于 Volcano `pytorch` 插件调度（参数为 `--master=master --worker=worker --port=23456`），提供 `master` 与 `worker` 两个任务角色。通用资源、镜像、挂载与环境变量规则参见[作业配置参考](./job-configuration.md)。

## 角色与资源配置

- **角色副本数**：`master` 的 `replicas` 必须保持为 `1`（插件会为每个 `master` Pod 分配 `RANK=0`，多个 `master` 会导致冲突）；`worker` 默认为 `1`，可按节点数量增加。
- **单 Pod 资源与调度**：资源配置按单个 Pod 生效，总资源需求为所有 `master` 与 `worker` 副本资源之和。后端将 `minAvailable` 设为总副本数，只有集群能够同时满足全部副本时作业才会启动。
- **一致的运行环境**：`master` 与 `worker` 两个角色都需要配置相同的代码目录挂载、工作目录、依赖环境以及匹配节点的镜像架构。

## 自动注入的环境变量

按仓库推荐部署的 [Volcano v1.10.0 `pytorch.go`](https://github.com/volcano-sh/volcano/blob/v1.10.0/pkg/controllers/job/plugins/distributed-framework/pytorch/pytorch.go) 实现（核心环境变量行为与 v1.13.0 一致），插件会为各 Pod 注入以下环境变量：

| 变量名 | 说明 |
| --- | --- |
| `MASTER_ADDR` | `master` Pod 的 DNS 地址 |
| `MASTER_PORT` | 固定为 `23456` |
| `WORLD_SIZE` | `master` 与 `worker` 副本总数（**Pod 数量**，并非通用意义上的总 GPU 进程数） |
| `RANK` | `master` 为 `0`，`worker` 依次为 `worker 索引 + 1`（`1..N`） |

Crater 不会自动注入 `LOCAL_RANK`。使用 `torchrun`（`python -m torch.distributed.run`）等启动器时，会由启动器在每个 Pod 内创建本地进程并设置进程级的 `WORLD_SIZE` 与 `LOCAL_RANK`：每 Pod 运行 `1` 个进程时总进程数等于 Pod 数；每 Pod 运行 `g` 个进程时总进程数等于 `Pod 数 × g`。若集群部署了其他 Volcano 版本，请以实际集群插件行为为准。

## 启动命令示例

在 `master` 和 `worker` 两个角色的表单中，**工作目录（`workingDir`）**与**启动命令（`command`）**默认均为空；设置 `command` 时，后端以 `root`（`RunAsUser: 0`）执行 `[sh, -c, command]`（未指定 `shell` 时默认 `sh`），留空则沿用镜像入口。

提交前请准备好包含 PyTorch 与所需依赖的镜像，并在持久化挂载目录 `/workspace/train.py` 中实现 `torch.distributed` 初始化、模型封装（如 `DistributedDataParallel`）、分布式采样（如 `DistributedSampler`）以及检查点保存逻辑。在 `master` 和 `worker` 两个角色中均将工作目录设为 `/workspace`，并填写相同启动命令：

```bash
python -m torch.distributed.run \
  --nnodes="$WORLD_SIZE" --nproc-per-node=1 \
  --node-rank="$RANK" --master-addr="$MASTER_ADDR" \
  --master-port="$MASTER_PORT" /workspace/train.py
```

- **单 Pod 多卡**：若每个 Pod 分配了 `g` 张 GPU 并希望启动 `g` 个进程，将 `--nproc-per-node` 设为 `g`（确保每个 Pod 至少分配 `g` 张 GPU），不要把单 Pod 内的 GPU 数量重复计入 `worker` 副本数。
- **验证状态**：启动参数展开、表单字段与 Volcano `pytorch` 插件环境变量契约已验证通过，未在集群执行完整分布式训练。

## 作业生命周期与排查

`master` 成功退出后整个作业标记为完成；`master` 失败退出会终止整个作业。建议在训练代码中由主进程将模型权重和输出写入持久化挂载目录。

可通过 CLI 查看作业状态、事件、日志与实际注入的环境变量：

```bash
crater job get JOB
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
