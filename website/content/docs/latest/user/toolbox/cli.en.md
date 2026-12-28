---
title: Crater CLI Guide
description: Explore job, resource, and file management in Crater CLI and find help for your installed version.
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

Crater CLI lets you manage jobs, resources, and files from your terminal.

- Sign in with LDAP or your platform password, or use single sign-on (SSO) in a browser.
- Switch users and [scheduling accounts](../quick-start/user-account.mdx), and check nodes, available resources, and images.
- Submit single-node, interactive, and distributed jobs. You can start from a template or clone an existing job, adjust the [job settings](../quick-start/job-configuration.md), and preview them before submitting.
- Check queue status, events, and logs, and connect to running jobs with `exec` or [SSH](./ssh/ssh-func.md).
- Manage remote files and download models and datasets on the platform.
- Read JSON output in scripts or use [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills) to let an AI assistant work with Crater.

## Installation and help

```bash
npm install -g @raids-lab/crater-cli
crater --help
```

Run `crater auth login --help` to see the sign-in options. After signing in, run `crater compatibility` to check whether your CLI and the current platform are compatible.

Commands, flags, and resource units can vary by version. Check `--help` on your machine. Run `crater job --help` to list job commands or `crater job create custom --help` to see the options for custom jobs.
