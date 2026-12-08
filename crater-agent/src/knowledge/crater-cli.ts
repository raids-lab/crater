// Sources: cli/README.zh-CN.md, cli/skills/crater-cli-auth, crater-cli-read,
// and website/content/docs/user/toolbox/cli.md.
export const craterCLIUserKnowledge = `## Crater CLI
- Crater CLI 是安装在本机终端的 Crater 命令行客户端，命令名是 crater，通过 Crater HTTP API 在当前登录身份和账户下操作平台。它可查询作业和账户、连接运行中的作业，并用于脚本化操作。网页里的 Crater-Agent 可以介绍 CLI 的用法。
- 安装命令是 npm install --global @raids-lab/crater-cli。用 crater --help 查看命令，用 crater version 查看版本和构建信息。
- 使用 crater auth login 登录自己的 Crater 平台，平台、用户名和登录方式以部署配置为准。用 crater account current 确认当前账户，用 crater job ls 查看作业，用 crater job ls --all 包含已结束的作业。
- crater job pods JOB 查看 Pod。crater job exec JOB 打开运行中作业内的任务用户 shell；crater job exec JOB -- python -V 执行单条命令。JOB 是平台作业标识，多 Pod 或容器时需指定目标。命令执行需要相互兼容的 CLI 和后端版本，以及本人当前账户的作业权限。
- CLI 可从本机发起命令，网页 Agent 的实际能力仍以当前能力契约为准。仅在用户问到具体命令时展开示例。
- 官方资料：https://github.com/raids-lab/crater/tree/main/cli 和 https://raids-lab.github.io/crater/zh/docs/user/toolbox/cli/。`;
