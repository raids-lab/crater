---
name: crater-cli-read
version: 1.3.5
description: "Crater CLI 用户视图读取域：指导 AI Agent 通过 crater node、job、image、account、resource、dataset、model-download、pod 等用户可见命令查看平台只读信息。管理员视图请使用 crater-cli-admin-read。"
metadata:
  requires:
    bins: ["crater"]
  cliHelp: "crater node --help && crater job --help && crater image --help && crater download --help && crater billing --help && crater order --help && crater pod --help"
---

# Crater CLI 读取

**CRITICAL — 开始前 MUST 先读取 `crater-cli-shared`（可能路径：[`../crater-cli-shared/SKILL.md`](../crater-cli-shared/SKILL.md)），其中包含全局选项、非交互调用、错误处理和敏感信息规则。**

通过 `crater node`、`crater job`、`crater image`、`crater account`、`crater resource`、`crater dataset`、`crater model-download`、`crater pod` 等用户视图命令帮助用户查看 Crater 平台信息时，遵守本规则。管理员视图请使用单独的 `crater-cli-admin-read` Skill。

## 适用场景

- 用户需要查看集群节点列表或节点详情。
- 用户需要查看节点上的 Pod 或节点 GPU 详情。
- 用户需要查看作业列表、作业详情、作业 Pod、事件或 YAML。
- 用户需要查看可见镜像或创建作业时可用的镜像。
- 用户需要查看自己可见的账户、资源、数据集/模型、模板、模型下载、审批单、用户详情、计费或上下文摘要。
- 用户需要查看 Pod 容器、事件、日志、Ingress 或 NodePort。
- 用户需要把平台只读数据交给脚本或 AI Agent 继续处理。

## 安全原则

- 本领域命令均为只读命令，不修改平台资源。
- 仍需先确认存在 active credentials；不要要求用户提供 token 或 `state.json` 内容。
- 脚本化或 Agent 场景优先使用 `--json --no-interactive`。
- 不主动调用 token、secret、credential、websocket、terminal 或 log streaming 端点；这些不是普通只读清单能力。
- 不要在普通用户场景调用管理员命令；如果用户明确要求管理员或平台级数据，切换到 `crater-cli-admin-read`。

## 节点 CPU 型号

`crater node get <name> --json` 的 `data.node.cpuModel` 是可选字符串，例如 `Intel Xeon Silver 4210`，来自后端读取的节点标签 `crater.raids.io/cpu-model`（标签中的下划线会还原为空格），用于识别 CPU 产品型号。它不同于 `arch`（架构）、CPU 核数和资源使用量，不能据此判断实时负载或保证调度性能。

字段缺失或为空表示型号未知、节点未配置标签或后端尚未提供此字段，不代表节点没有 CPU；不要根据架构、family 或 model 编号猜测产品型号。面向用户的普通输出会在未知时显示 `-`。

## 常用范例

```bash
crater node ls --json
crater node get gpu-node-01 --json
crater node pods gpu-node-01 --namespace team-workloads --page-size 15 --json
crater node pods gpu-node-01 --namespace team-workloads --type batch.volcano.sh/v1alpha1/Job --json
crater node pods gpu-node-01 --all-namespaces --all-pages --json
crater node gpu gpu-node-01 --json
crater job ls --search experiment --page-size 15 --json
crater job ls --all --days 7 --search experiment --status Running,Pending --type pytorch --all-pages --json
crater job ls --interactive --json
crater job get my-job-name --json
crater job pods my-job-name --status Running --page-size 15 --json
crater job events my-job-name --json
crater job yaml my-job-name
crater image ls --page-size 15 --json
crater image ls --available --type jupyter --json
crater image build ls --page-size 15 --json
crater account ls --json
crater account current --json
crater resource ls --with-vendor-domain --json
crater dataset ls --json
crater template ls --json
crater model-download ls --category model --page-size 15 --json
crater download ls --status Downloading --page-size 15 --json
crater context resources --json
crater billing jobs --all --days 7 --search experiment --page-size 15 --json
crater order ls --status Pending --page-size 15 --json
crater user get wangjh --json
crater pod containers my-pod --namespace team-workloads --json
crater pod logs my-pod main --namespace team-workloads --tail 100 --json
```

## 排查顺序

1. 先用 `crater auth ls --json` 确认存在 active credentials。
2. 需要机器解析时加 `--json --no-interactive`，读取 stdout 中的 `data.*` 对象，例如 `data.nodes`、`data.jobs`、`data.images`、`data.resources`。
3. 公共分页列表默认每页 `15` 条，并返回 `data.pagination`。优先按页读取；只有明确需要完整结果时才使用 `--all-pages`。Job/download 使用服务端分页；Pod、工单、镜像、计费等数组列表会先完成命令约定的本地筛选再分页。
4. `node pods` 必须显式提供 `--namespace` 或 `--all-namespaces`；直接 `pod containers|events|logs|ingresses|nodeports` 必须提供 `--namespace`，也兼容旧的显式 namespace 位置参数。平台没有向普通用户暴露全局作业命名空间配置，因此不要猜测固定默认值；`job get|pods|events|yaml` 按作业 API 定位并保留后端真实 namespace。
5. 用 `account current --json` 查看当前账户的 `data.context.queue`。需要切换账户时使用 `crater-cli-auth` 中的账户切换流程；`account use` 会修改本地凭据。
6. Volcano 作业使用 `crater job`。AIJob/SPJob 读命令暂未暴露在本 Skill 中，避免错误使用不一致的后端 ID 契约。
7. API 失败时根据 stderr JSON 的 `category`、`code`、`context.http_status` 判断是未登录、无权限、资源不存在还是服务端错误；`usage_error` 有 `context.issues` 时一次修正全部字段。
8. 作业 `status` 为 `Pending` 时不能单独判断阶段：读取 `--json` 记录中的 `podGroupPhase`，`Pending` 为未准入、`Inqueue` 为已准入等待节点、`Running`/`Completed` 为节点已分配正在启动；这些是 PodGroup 阶段，不能作为 `--status` 的筛选值。完整状态含义见 crater-cli-job Skill 的 Job Status 一节。

## 用户字段配置

用 `crater user fields --json --no-interactive` 单独获取当前启用的用户字段、名称和公开设置，再解释用户响应。字段可能改名，例如 `group` 可以表示毕业年份，不能只靠内置键名猜测含义。表格模式会读取配置，名称回退规则与 Web 相同：当前地区、基础语言、按归一化语言键字典序选其他非空名称、内置名称。`crater admin user ls --json` 只获取用户列表，保留新增响应字段，不附带配置请求；Agent 应按需先运行字段配置命令。空值不表示字段关闭。
