---
title: 交互式作业
description: 开箱即用的 Jupyter Lab，交互式作业的创建和管理等相关内容
---

**交互式作业**功能为用户提供了**开箱即用的 Jupyter Lab 和 Web IDE** ，本文档旨在阐述交互式作业的创建和管理等相关内容。

## 创建交互式作业

可在 **“平台概览”** 页面或 **“我的作业” -> ”交互式作业“** 页面点击 **”新建 Jupyter Lab“** 按钮，进入 Jupyter Lab 的新建页面。

![](./images/inter/start.webp)

在 **“新建 Jupyter Lab”** 页面可以**对交互式作业进行各项设置**：

- 作业名称
- 作业资源（包括 CPU 核数、内存使用量、是否使用 GPU、以及选择所使用的 GPU 型号）
- 容器镜像
- 设置数据挂载目录
- 添加环境变量
- 其他选项
  - 接收状态通知
  - 开启 CPU 绑核
  - 目标节点控制（白名单 / 黑名单模式）

关于资源配额、镜像架构、节点控制、环境变量、启动命令、存储挂载与端口转发等通用字段的详细规则与默认值，参见[作业配置参考](./job-configuration.md)。

- **默认存储挂载与持久化范围**：Jupyter Lab 默认将个人空间 `user` 挂载到 `/home/<用户名>`（与默认工作目录一致）；Web IDE 默认将 `user` 挂载到 `/home/<用户名>/workspace`、将 `user/.ssh` 挂载到 `/home/<用户名>/.ssh`（`HOME` 根目录 `/home/<用户名>` 本身未整体挂载）。最终持久化以实际生效的挂载路径为准，容器临时文件不会自动保存到共享存储。
- **存储配额检查条件**：仅当集群启用存储配额且作业配置了存储挂载时，后端才会校验个人空间配额；删除全部文件目录和数据集挂载后，作业会跳过存储配额检查并继续其他创建校验。配置了挂载且配额超额或用量查询失败时，系统会阻止创建并提示稍后重试或移除全部挂载。取消挂载前，请确认镜像、启动命令和工作目录不依赖这些文件，并为输出安排其他保存方式。

![](./images/inter/settings.webp)

交互式作业各项设置可采用**导入配置文件**进行，已经设置完成的作业也可以**导出配置文件**，以下为当前表单版本（`20261103`）的 Jupyter 导入示例：

```json
{
  "version": "20261103",
  "type": "jupyter",
  "data": {
    "jobName": "jupyter-demo",
    "sysAdminEnabled": false,
    "task": {
      "taskName": "training",
      "replicas": 1,
      "resource": {
        "cpu": 4,
        "memory": 8,
        "gpu": {
          "count": 1,
          "model": "<gpu-resource-name>"
        },
        "network": {
          "enabled": false
        },
        "vgpu": {
          "enabled": false
        }
      },
      "image": {
        "imageLink": "registry.example.com/your-org/jupyter-pytorch:24.08-py3",
        "archs": ["linux/amd64"]
      },
      "shell": "",
      "command": "",
      "workingDir": "/home/<username>",
      "ports": []
    },
    "volumeMounts": [
      {
        "type": 1,
        "subPath": "user",
        "mountPath": "/home/<username>"
      }
    ],
    "tensorboardLogDir": "",
    "envs": [],
    "nodeSelector": {
      "enable": false,
      "mode": "include",
      "nodes": []
    },
    "alertEnabled": false,
    "cpuPinningEnabled": false,
    "forwards": []
  }
}
```

导入后提交前，请按当前账户和集群实际情况替换上述示例中的占位符：

- `data.task.image.imageLink` 与 `archs`：替换为目标集群可拉取且包含 Jupyter Lab 的镜像地址与匹配架构。
- `data.task.resource.gpu.model`：替换为集群实际可用的加速卡资源名（不使用加速卡时将 `gpu.count` 设为 `0` 并移除 `model`）。
- `data.task.workingDir` 与 `data.volumeMounts[0].mountPath`：将 `<username>` 替换为你的 Crater 用户名（例如 `/home/alice`），保持 `subPath` 为逻辑根目录 `"user"`。
- `data.tensorboardLogDir`：留空时默认使用 `/home/<用户名>/tensorboard-runs/<唯一作业名>`，自定义时须填写绝对路径。

可以看到提交的作业已经成功运行。

![](./images/inter/success.webp)

## 管理已创建作业

- 点击作业名称可以跳转至作业详情页
- 详情：跳转至作业详情页
- 克隆：可使用当前作业配置克隆作业（方便用户重复提交类似配置的作业）
- 停止：停止当前作业，并释放所占用资源

![](./images/inter/options.webp)

点击“克隆”可以看到如下页面：

![](./images/inter/clone.webp)

可以看到自动创建了和被克隆作业相同配置的作业（自动填充），用户可以略作调整后提交。

## 作业详情页

作业详情页包含了作业所属账户、作业创建者、作业状态、创建时间、开始时间、完成时间等基本信息。

同时提供所种对作业进行监控与管理的方式。

![](./images/inter/detail.webp)

### 作业 YAML

- 作业 YAML：点击可以查看作业 YAML 文件

![](./images/inter/yaml.webp)

### 资源监控

- 资源监控：点击跳转至作业 Grafana 监控页面

![](./images/inter/monitor.webp)

### 交互式页面

- 交互式页面：点击跳转至 Jupyter Notebook

![](./images/inter/jupyter.webp)

### Terminal

- Terminal：点击进入作业 Web Terminal

![](./images/inter/terminal.webp)

### 外部访问

- 外部访问：对作业进行外部访问规则控制，详见[设置外部访问规则](../toolbox/external-access/ingress-rule.md).

![](./images/inter/ingress.webp)

### 日志与诊断

- 日志与诊断：查看作业日志，便于故障定位与分析

![](./images/inter/log.webp)
