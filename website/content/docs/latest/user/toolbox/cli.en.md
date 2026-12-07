---
title: Crater CLI Guide
description: Install and sign in to Crater CLI, submit and inspect jobs, manage remote files, open job shells, and connect over SSH.
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI (`@raids-lab/crater-cli`) lets you sign in, switch scheduling accounts, submit and inspect jobs, transfer remote files, and connect to running containers from your terminal. See [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) for the authoritative command contract and full flag list.

## Installation, Sign-In, and Environment Checks

```bash
npm install -g @raids-lab/crater-cli
crater version
crater auth login --platform https://crater.example.com --mode normal
crater compatibility
```

When `--username` and `--password` are omitted, `crater auth login` prompts interactively (supported modes: `normal` or `ldap`). To inspect or switch your active account and check cluster queues, nodes, and resources:

```bash
crater account ls
crater account current
crater account use NAME
crater job ls
crater job queue --mine
crater node ls
crater resource ls
```

Pass the exact `name` returned by `crater account ls` to `crater account use NAME` rather than a nickname or numeric ID. Regular user commands stay under their resource domain (`crater job ...`, `crater image ...`), while administrator commands live under `crater admin ...` instead of an `--admin` flag.

## Common Task Reference

| Task | Commands | Notes |
| --- | --- | --- |
| Inspect jobs and logs | `crater job get JOB`, `crater job pods JOB`, `crater job events JOB`, `crater job logs JOB` | `JOB` is the platform job name from `crater job ls` |
| Submit custom or interactive jobs | `crater job create custom`, `crater job create jupyter\|webide` | Supports CLI flags or `--file <json>` |
| Submit distributed jobs | `crater job create pytorch --file <json>`, `crater job create tensorflow --file <json>` | `--file` consumes **backend request JSON**, not the Web UI template envelope |
| Manage remote files | `crater file ls [remote-path]`, `crater file upload <local-file> <remote-path>`, `crater file download <remote-file> [local-path]` | Remote logical roots are `user`, `public`, and `account` |
| Download models and datasets | `crater download create`, `crater download model <NAME>`, `crater download dataset <NAME>`, `crater download ls`, `crater download logs <ID>` | Downloads run server-side rather than to your local machine |
| List images and builds | `crater image ls`, `crater image build ls` | Use `crater image ls --available` to list selectable job images |
| Check orders and templates | `crater order ls`, `crater order get <ID>`, `crater template ls`, `crater template get <ID>` | View approval requests and saved job templates |

### Submitting and Tracking a Custom Training Job

The example below uploads a script and submits a single-node training job (replace `IMAGE` and paths with an accessible image and existing remote directory; see [Job Configuration Reference](../quick-start/job-configuration.md) for CLI vs. Web defaults):

```bash
crater file ls user
crater file upload ./train.py user/project/train.py
crater job create custom \
  --name training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

After submission, track the platform job name returned on creation:

```bash
crater job ls
crater job logs JOB
```

For distributed jobs (`crater job create pytorch --file <json>` and `crater job create tensorflow --file <json>`), supply a JSON file matching the backend request DTO contract rather than the Web UI `{version, type, data}` template envelope.

---

After signing in to Crater CLI, use `crater job ls` to find the platform job name, then connect to your running job. Replace `JOB` below with that name. These commands support CPU-only nodes, domestic accelerators and other supported nodes. `job exec` requires a backend providing the feature (API v7), with no local kubectl, kubeconfig or container SSH service needed.

## Open Your Shell

Run in a local terminal:

```bash
crater job exec JOB
```

The CLI forwards input, allocates a terminal, tracks its size, and opens the task user's interactive login shell in their HOME. It restores the local terminal on exit. For multiple Pods or containers, select `--pod POD` and `--container CONTAINER`; use `crater job pods JOB` to inspect candidates.

## Run Commands and Scripts

```bash
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB -it -- python
crater job exec JOB --json --no-interactive -- python -V
```

Place the command and arguments after `--`; argument boundaries are preserved. For pipelines, variable expansion or redirection, explicitly use `-- sh -c '...'`. `-i` forwards stdin. `-t` allocates a terminal and requires `-i` and local terminal input/output; it cannot be combined with `--json` or `--no-interactive`.

Ordinary mode streams stdout and stderr separately; TTY mode merges them. Successful JSON results appear in `data.exec`, containing the target, stdout, stderr and `exit_code`, with a combined output limit of 16 MiB. Redirect ordinary output for large or binary results. A nonzero remote exit makes the CLI return status 4; the remote status is available in the error's `context.exit_code`.

## User Environment

Exec selects the task user from `NB_USER` or uses the current container user. HOME and shell come from the container’s user database. Each shell controls its startup files.

Exec starts with the container environment and loads the task user’s shell configuration. Configure variables needed by the command in the container environment or shell startup files. Commands retain the container working directory when accessible, otherwise HOME. Interactive shells start in HOME.

Non-TTY commands first probe the user's exported shell environment (up to 10 seconds and 1 MiB), discard startup output, then execute the original arguments. If configuration blocks or you only need container settings, use:

```bash
crater job exec JOB --env-mode container -- env
```

This mode retains the task user and HOME. Aliases and shell functions require an explicit shell command. Custom images bypassing platform startup must prepare the task user in the image or at job startup. Images also need `/bin/sh`, `env -0`, basic utilities such as dd/wc, and runuser, sudo or su for user switching. Missing users or failed identity switches stop execution.

## WebIDE and Jupyter Jobs

`job exec` starts a new process in the same job container. WebIDE, Jupyter and existing Notebooks continue running. It uses the task user's environment without reading WebIDE's selected Python interpreter or attaching to a Notebook kernel. Select a specific Conda environment or interpreter explicitly:

```bash
crater job exec JOB -- conda run -n myenv python script.py
crater job exec JOB -- /opt/conda/envs/myenv/bin/python script.py
```

## Enter Jobs as a Platform Administrator

Platform administrators can find a job name with `crater admin job ls` and open its shell with `crater admin job exec JOB`. Use `crater admin job exec JOB -- COMMAND` to run a command. This uses the current login and accepts the same targeting and output options as `job exec`. It requires backend API v10.

## Use Local SSH

Configure the container SSH service and public key using the [SSH guide](./ssh/ssh-func.md), then run:

```bash
crater job ssh JOB
crater job ssh JOB --connect
crater job ssh JOB --connect --identity-file ~/.ssh/id_ed25519
crater job ssh JOB --connect --user USER
```

`job ssh` prints the address. With `--connect`, local OpenSSH connects using your SSH configuration and host-key checks. The platform login username is the default. Set `--user` for a different container account and `--identity-file` to select a key. Interactive connections require a local terminal.

If the image permits SSH password authentication and you have neither a usable key nor a container password, enter the job with `crater job exec JOB`. Run `sudo passwd "$(id -un)"` in the container and enter the password at the terminal prompt. Root can run `passwd` directly. Exec works without a container password, while setting one requires root or usable sudo. This password belongs to the container user and is separate from the platform LDAP password. Connect with `crater job ssh JOB --connect` and specify `--user` if needed.

SSH retains platform administrator access to jobs, while ordinary users require ownership in the current account. `job exec` always requires ownership in the current account. SSH automatically selects the job's main container even when sidecars are injected into the Pod.
