---
title: Crater CLI 使用指南
description: 了解 Crater CLI 支持的作业、资源和文件管理功能，以及如何查看本机命令帮助。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - Crater CLI Skills
  - crater job create
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI 是在终端中管理作业、资源和文件的命令行工具。

- 使用 LDAP 或平台密码登录，也可以在浏览器中完成单点登录（SSO）。
- 切换用户和[调度账户](../quick-start/user-account.mdx)，查看节点、可用资源和镜像。
- 提交单机、交互式和分布式作业。你可以从模板创建作业或克隆已有作业，调整[作业配置](../quick-start/job-configuration.md)并在提交前预览。
- 查看排队情况、事件和日志，通过 `exec` 或 [SSH](./ssh/ssh-func.md) 连接运行中的作业。
- 管理远程文件，在平台上下载模型和数据集。
- 在脚本中读取 JSON 输出，或通过 [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills) 让 AI 助手操作 Crater。

## 安装与帮助

```bash
npm install -g @raids-lab/crater-cli
crater --help
```

用 `crater auth login --help` 查看登录方式。登录后，运行 `crater compatibility` 检查 CLI 与当前平台是否兼容。

命令、参数和资源单位可能随版本变化，请以本机的 `--help` 输出为准。用 `crater job --help` 查看作业命令，用 `crater job create custom --help` 查看自定义作业的参数。
