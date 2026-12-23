---
title: Job Configuration Reference
description: Reference for Crater job resources, container images, node control, accounts, environment variables, startup commands, storage mounts, and port forwarding.
audience: user
keywords:
  - Crater
  - job configuration
  - resources
  - volume mounts
  - environment variables
  - node selector
  - port forwarding
related:
  - ./interactive.md
  - ./batchprocess.md
  - ./pytorch-ddp.md
  - ./tensorflow-ps.md
  - ./job-lifecycle.md
  - ../toolbox/tensorboard-panels.md
  - ../toolbox/external-access/ingress-rule.md
---

This page summarizes common fields shared across Crater job forms and CLI creation commands. For CLI usage and cluster inspection, see the [Crater CLI Guide](../toolbox/cli.md).

## Resources and Replicas

Each resource block defines the request **per Pod**. For distributed jobs, `replicas` per role is an integer `>= 1` (default `1`). Single-node and interactive jobs effectively run with `1` replica.

| Field | Web Default and Schema | CLI Behavior | Notes |
| --- | --- | --- | --- |
| CPU | Default `1` core; integer `>= 0` | Fractional values allowed (e.g. `0.5`, `2`) | `0` does not mean unlimited quota |
| Memory | Default `2` GiB; integer `>= 0` | Kubernetes quantity (e.g. `4Gi`) | `0` does not mean unlimited quota |
| GPU count | Default `0` (disabled) | Non-negative integer (default `0`) | When `> 0`, select an advertised GPU resource |
| vGPU | Off by default | Configured in request payload when supported | Units/quantities come from the installed device plugin; no fixed universal percentage or memory unit |
| RDMA | Off by default | Set resource requests through `--file` | Requests `1` selected network resource per Pod |

- **GPU resource names**: Advertised GPU resources vary by cluster. Check the Web dropdown or run `crater resource ls` rather than assuming every site provides a specific model such as `nvidia.com/a100`.
- **Web RDMA and vGPU conditions**: The converter includes RDMA or vGPU settings only when a GPU model is selected and `gpu.count > 0`. Enabling RDMA allocates the network resource only; it does not configure training NCCL settings and requires matching node hardware, device plugins, and image libraries.
- **Total resource example**: A distributed job with `master` (1 replica × 2 CPU / 4 GiB / 1 GPU) and `worker` (2 replicas × 4 CPU / 8 GiB / 1 GPU) requests `10 CPU / 20 GiB / 3 GPUs` in total.

## Container Image

Crater detects the supported Linux architectures when you import an image link. Use the **Architecture** filter to find images. At job submission Crater checks the registry again, intersects the verified platforms with your node constraints, and pins the image digest for that run. The template keeps the original reference. Cloning a tag follows its current target. Use a digest in the template to reproduce the same image.

You can select older Jupyter snapshots with no recorded architecture and tags with conflicting registrations. Crater checks the image at submission without editing other users’ registrations. For new snapshots, Crater checks the registry after the build and keeps the source node’s architecture hint, if available, when that check fails.

If the registry denies anonymous access to the root reference (401/403), Crater keeps the original reference so Kubernetes can use its pull credentials, such as `imagePullSecrets`. Scheduling uses unverified hints, in order of priority from the job, your own registrations, then visible shared registrations. If registrations at the same priority disagree, choose an architecture in the job form or specify `--arch` in the CLI. With no hints, Crater defaults to AMD64. Node constraints still apply. Timeouts, rate limits and child manifest errors still block submission.

## Node Control

Target node control is off by default. When enabled, the include/exclude node list becomes required `kubernetes.io/hostname` `In`/`NotIn` node affinity, and the enabled node list cannot be empty.

Node control does not override resource, GPU, image architecture, or account quota constraints. If submission fails pre-creation checks—such as placement checks evaluated against current cluster nodes and constraints, per-job requests exceeding your queue limit (checked only when an administrator has enabled queue quota and configured valid limits for the current queue), or storage quota checks—the backend **rejects job creation immediately** without creating a job. Jobs that pass submission checks enter the scheduling queue and remain `Pending` when cluster capacity or matching nodes are temporarily unavailable. See [Job Lifecycle](./job-lifecycle.md) for scheduling and state transitions, or inspect with `crater job ls`, `crater job queue --mine`, and `crater job events JOB`, then check image and Pod logs.

## Account

In Crater, an **Account** is the scheduling queue and accounting context, not your login username. See [User and Account](./user-account.mdx). Verify your current account, quota limits, and available cluster resources before submitting jobs.

## Environment Variables and TensorBoard Log Directory

- **Environment variables (`envs`)**: Both name and value must be non-empty in the Web form (default `[]`). In distributed jobs, `envs` are shared across all roles.
- **Variable expansion and order**: `envs` are written into the Pod container's `env` list. Kubernetes expands `$(VAR_NAME)` in `env[].value` using variables defined **earlier** in the same `env` list (order matters), while `$VAR_NAME` is expanded at runtime by the container shell. For example, defining `TRAIN_ROOT=/workspace` first and `OUTPUT_DIR=$(TRAIN_ROOT)/output` after it resolves `OUTPUT_DIR` to `/workspace/output`. Do not store credentials or tokens in shared templates.
- **Reserved variables**: The backend `GenerateEnvs` appends `NB_USER`, `NB_GID`, and `NB_UID` **after** user-defined `envs`, so earlier entries cannot reference `$(NB_USER)` via Kubernetes expansion. The PyTorch plugin injects `MASTER_ADDR`, `MASTER_PORT`, `RANK`, and `WORLD_SIZE`. Do not override these reserved variables.
- **TensorBoardLogDir**: In Web forms, `tensorboardLogDir` accepts an absolute path or an empty string. When left empty, the frontend fills `TENSORBOARD_LOGDIR` in `envs`: `/home/<username>/workspace/tensorboard-runs/__CRATER_JOB_NAME__` for WebIDE, and `/home/<username>/tensorboard-runs/__CRATER_JOB_NAME__` for Jupyter, Custom, PyTorch DDP, and TensorFlow PS. The backend only replaces `__CRATER_JOB_NAME__` with the generated unique job name and **does not resolve relative paths**. CLI and API requests have no standalone `tensorboardLogDir` field and must pass `TENSORBOARD_LOGDIR` in `envs`. Training code must write actual TensorBoard event files to this directory; if you change mounts, verify the log path remains inside a persistent mount. See [TensorBoard Panels](../toolbox/tensorboard-panels.md).

## Shell, Startup Command, and Working Directory

| Entry Point | Default `shell` | Default `workingDir` | Default `command` |
| --- | --- | --- | --- |
| Web Custom (single-node) | `/crater-start.sh` | `/home/<username>` | Empty (keeps image entrypoint/cmd) |
| CLI `crater job create custom` | `sh` | `/workspace` | Empty (keeps image default command) |
| Web Distributed (PyTorch / TensorFlow) | Unset (`sh` if command is set) | Unset | Unset |

The Web Custom **Shell** dropdown maps UI labels to submitted values and execution identities as follows:

| UI Label | Submitted `shell` Value | Container Execution Identity | Behavior |
| --- | --- | --- | --- |
| `bash` (`Regular User` badge, default) | `/crater-start.sh` | `NB_USER` | Wrapper script prepares `NB_USER` and runs via `sudo` using the first available shell in `/bin/zsh`, `/bin/bash`, `/bin/sh` |
| `bash` (`ROOT User` badge) | `bash` | `root` (`RunAsUser: 0`) | Executes `["bash", "-c", command]` directly |
| `sh` (`ROOT User` badge) | `sh` | `root` (`RunAsUser: 0`) | Executes `["sh", "-c", command]` directly |

- **Execution behavior**: Containers are created with `RunAsUser: 0` and `RunAsGroup: 0`. When `command` is non-empty, the container runs `[shell, -c, command]` (defaulting `shell` to `sh` when omitted in backend requests). When `command` is empty, the image's default `ENTRYPOINT` / `CMD` is preserved.
- **Startup wrapper**: Selecting the regular-user option in Web Custom uses `/crater-start.sh`, which requires `/bin/bash`, `groupadd`/`useradd`, `sudo`, and a supported shell inside the image. Root options, distributed jobs, and CLI defaults run the target shell directly without `/crater-start.sh`.
- **Command example**: Enter raw command text in the Web **Startup Command** box without wrapping the entire input in outer quotes. After mounting `user/project` to `/workspace` and setting `workingDir` to `/workspace`, use:

```bash
python train.py --output-dir /workspace/output
```

To change directories inside a command, run `cd /workspace && python train.py`. Multi-line scripts and `#` comments are supported; `&&` stops on the first failure, whereas `;` continues even if an earlier command fails.

## Storage Mounts

Default mounts and working directories vary by job type. Persistence is governed by the **actual configured mount paths**:

| Job Type | Default Mount (`subPath` -> container path) | Default `workingDir` | Notes |
| --- | --- | --- | --- |
| WebIDE | `user` -> `/home/<username>/workspace`<br/>`user/.ssh` -> `/home/<username>/.ssh` | `/home/<username>` | The `HOME` root `/home/<username>` itself is not mounted as a whole; write persistent data under `workspace` or another mounted path |
| Jupyter / Custom (single-node) | `user` -> `/home/<username>` | `/home/<username>` | Mounts personal workspace directly at the user's home directory |
| PyTorch DDP / TensorFlow PS | `user` -> `/home/<username>` | Unset | Shared across all roles; adjust mounts and `workingDir` as needed |

Mount paths must be absolute, cannot contain `..` or `//`, cannot mount `/`, and must have distinct normalized mountpoints.

- **Mount types**: Workspace mounts (`type: 1`, by `subPath`) and dataset mounts (`type: 2`, by dataset ID). Access and shared permissions are enforced by the platform.
- **Persistence**: Only files written to a persistent mount path survive job completion or deletion. The container root filesystem and unmounted paths (such as top-level files in `/home/<username>` under WebIDE's default mounts, or `/tmp`) do not persist automatically.
- **Quota checks**: The backend checks personal storage quota only when cluster storage quota is enabled and the job has at least one storage mount; otherwise, quota checking is skipped. Quota failures or exceeded usage block submission.

## Forward Rules and External Access

Forward rules (`forwards`) default to `[]`. Each rule `name` uses 1–20 lowercase ASCII letters and `port` `1–65535` (for example `web:8080`). The process inside the container must listen on `0.0.0.0` and the target port.

Listening on a container port alone does not expose external ingress; see [Ingress Rules](../toolbox/external-access/ingress-rule.md). Add appropriate authentication to any exposed service.
