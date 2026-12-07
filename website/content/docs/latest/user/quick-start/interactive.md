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

如果作业不依赖共享存储，可以删除全部文件目录和数据集挂载后提交。无存储挂载的作业跳过存储配额检查，即使个人目录已满或配额查询失败也可继续其他创建校验。有挂载时，配额或用量查询失败会阻止创建，并提示稍后重试或移除全部挂载；这不一定表示 Ceph 集群故障。取消挂载前，请确认镜像、启动命令和工作目录不依赖这些文件，并为输出安排其他保存方式，容器临时文件不会自动保存到共享存储。

![](./images/inter/settings.webp)

交互式作业各项设置可采用**导入配置文件**进行，已经设置完成的作业也可以**导出配置文件**，示例如下：

```json
{
  "version": "20260922",
  "type": "jupyter",
  "data": {
    "jobName": "DL-bench-test",
    "task": {
      "taskName": "training",
      "replicas": 1,
      "resource": {
        "cpu": 2,
        "memory": 8,
        "gpu": {
          "count": 1,
          "model": "nvidia.com/a100"
        },
        "network": {
          "enabled": false
        },
        "vgpu": {
          "enabled": false
        }
      },
      "image": {
        "imageLink": "harbor.act.buaa.edu.cn/crater-images/nvidia-pytorch:24.08-py3",
        "archs": ["linux/amd64"]
      },
      "shell": "",
      "command": "",
      "workingDir": "/home/liuxw24",
      "ports": []
    },
    "volumeMounts": [
      {
        "type": 1,
        "subPath": "liuxw24",
        "mountPath": "/home/liuxw24"
      }
    ],
    "envs": [],
    "nodeSelector": {
      "enable": false,
      "mode": "include",
      "nodes": []
    },
    "alertEnabled": true,
    "cpuPinningEnabled": false,
    "forwards": []
  }
}
```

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
