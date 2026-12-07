---
title: TensorFlow PS 分布式训练
description: 在 Crater 中基于 Volcano env 与 svc 插件配置并运行 TensorFlow Parameter Server（PS）训练作业。
audience: user
keywords:
  - Crater
  - TensorFlow
  - Parameter Server
  - TF_CONFIG
  - 分布式训练
related:
  - ./job-configuration.md
  - ./pytorch-ddp.md
  - ./batchprocess.md
  - ../toolbox/cli.md
---

Crater 的 TensorFlow PS 作业在后端启用的是 Volcano `env` 与 `svc` 插件，而非 Volcano `tensorflow` 插件。作业包含 `ps`（参数存储与更新）和 `worker`（执行训练）两个角色。通用资源、镜像与挂载规范参见[作业配置参考](./job-configuration.md)。

## 角色、端口与资源

- **角色与副本数**：任务角色名为 `ps` 和 `worker`，默认各 `1` 个副本。资源按单个 Pod 生效，调度器 `minAvailable` 为两类角色副本数之和。例如：`ps`（1 × 1 CPU / 2 GiB）+ `worker`（2 × 4 CPU / 8 GiB / 1 GPU）合计请求 `9 CPU / 18 GiB / 2 GPU`。
- **内部通信端口**：本例在每个角色配置名称 `tfjob`、端口 `2222`，并让训练服务监听同一端口；可按训练入口修改端口配置与启动脚本。

## 环境信息与 `TF_CONFIG` 构造

Crater 不会自动构造 `TF_CONFIG`，需要在启动脚本中结合插件提供的信息按角色与索引自行生成：

| 来源 | 内容 |
| --- | --- |
| `VC_TASK_INDEX` | Volcano `env` 插件注入的当前角色内 Pod 索引（`0..replicas-1`；旧版 `VK_TASK_INDEX` 同值） |
| `/etc/volcano/ps.host` | Volcano `svc` 插件挂载的 `ps` 节点主机名列表（每行一个） |
| `/etc/volcano/worker.host` | Volcano `svc` 插件挂载的 `worker` 节点主机名列表（每行一个） |

以下为放在挂载目录 `/workspace/bootstrap.py` 的启动包装示例（需配合已适配 PS 拓扑的 `/workspace/train.py` 使用，并确保两侧工作目录为 `/workspace`、代码挂载与镜像架构一致）：

```python
import json
import os
import pathlib
import runpy
import sys

role = sys.argv[1]
ps_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/ps.host").read_text().splitlines() if h]
worker_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/worker.host").read_text().splitlines() if h]

tf_config = {
    "cluster": {"ps": ps_hosts, "worker": worker_hosts},
    "task": {"type": role, "index": int(os.environ["VC_TASK_INDEX"])},
}
os.environ["TF_CONFIG"] = json.dumps(tf_config)
print("TF_CONFIG=" + os.environ["TF_CONFIG"], flush=True)
runpy.run_path("/workspace/train.py", run_name="__main__")
```

随后在 `ps` 角色执行 `python /workspace/bootstrap.py ps`，在 `worker` 角色执行 `python /workspace/bootstrap.py worker`。两个角色的 `workingDir` 与 `command` 默认均为未设置；设置 `command` 时，后端以 `root`（`RunAsUser: 0`）执行 `[sh, -c, command]`。

## 训练入口与 TensorBoard 约定

- 训练入口需要实现与 `ps` / `worker` 拓扑匹配的 TensorFlow 分布式训练逻辑，并从 `TF_CONFIG` 读取集群地址和角色。
- 若使用 TensorBoard 记录全局指标，约定由 `worker-0`（即 `TF_CONFIG` 中 `task.type == "worker"` 且 `task.index == 0`）作为 chief 写入 `TENSORBOARD_LOGDIR`，避免 `ps` 或其他 worker 重复写入同一事件目录。
- 部分 TensorFlow 版本或分发协议要求额外的 `coordinator` 角色，而当前双角色表单仅提供 `ps` 与 `worker`；请选用匹配该双角色拓扑的训练入口，需独立 `coordinator` 角色的协议须单独编写作业规范。
- **验证状态**：`bootstrap.py` 的 `TF_CONFIG` 生成逻辑、表单字段与后端 `env`/`svc` 插件契约已验证通过，未在集群执行完整 TensorFlow 训练。

## 生命周期与排查

当 `worker` 任务完成时，整个作业即标记为完成；退出前将检查点和结果写入持久化挂载目录。通过日志查看启动脚本打印的 `TF_CONFIG`；`job exec -- env` 只能查看容器初始环境，读取不到另一个 Python 进程运行后设置的变量。

```bash
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
