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

An image link is required. Select architectures supported by the image so scheduling constrains Pods to compatible nodes. Pin an image tag or digest for reproducible runs.

## Node Control

Target node control is off by default. When enabled, the include/exclude node list becomes required `kubernetes.io/hostname` `In`/`NotIn` node affinity, and the enabled node list cannot be empty.

Node control does not override resource, GPU, image architecture, or account quota constraints; incompatible combinations leave the job queued or pending. Start troubleshooting with `crater job ls`, `crater job queue --mine`, and `crater job events JOB`, then check image and Pod logs.

## Account

In Crater, an **Account** is the scheduling queue and accounting context, not your login username. See [User and Account](./user-account.mdx). Verify your current account, quota limits, and available cluster resources before submitting jobs.

## Environment Variables and TensorBoard Log Directory

- **Environment variables (`envs`)**: Both name and value must be non-empty in the Web form (default `[]`). In distributed jobs, `envs` are shared across all roles. Example: `OMP_NUM_THREADS=4`.
- **Literal values**: Values are passed as literal strings; shell expansion happens inside the container at runtime, not in the form. Do not store credentials or tokens in shared templates.
- **Reserved variables**: The platform injects `NB_USER`, `NB_UID`, and `NB_GID`; the PyTorch plugin injects `MASTER_ADDR`, `MASTER_PORT`, `RANK`, and `WORLD_SIZE`. Do not override them.
- **TensorBoardLogDir**: Use the dedicated `tensorboardLogDir` field. The backend injects `TENSORBOARD_LOGDIR` and resolves relative paths; see [TensorBoard Panels](../toolbox/tensorboard-panels.md).

## Shell, Startup Command, and Working Directory

| Entry Point | Default `shell` | Default `workingDir` | Default `command` |
| --- | --- | --- | --- |
| Web Custom (single-node) | `/crater-start.sh` | `/home/<username>` | Empty (keeps image entrypoint/cmd) |
| CLI `crater job create custom` | `sh` | `/workspace` | Empty (does not inherit Web defaults) |
| Web Distributed (PyTorch / TensorFlow) | Unset (`sh` if command is set) | Unset | Unset |

- **Execution behavior**: When `command` is non-empty, the container runs `[shell, -c, command]` (defaulting `shell` to `sh` when omitted at the backend). When `command` is empty, the image's default startup command is preserved.
- **Startup wrapper**: `/crater-start.sh` is a platform-mounted startup wrapper; not all jobs use it. Arbitrary images must provide the required shell, utilities, and user setup if used with platform startup.
- **Command example**: After mounting `user/project` to `/workspace` and setting `workingDir` to `/workspace`, use:

```bash
python train.py --output-dir /workspace/output
```

To change directories inside a command, run `cd /workspace && python train.py`. Multi-line scripts and `#` comments are supported; `&&` stops on the first failure, whereas `;` continues even if an earlier command fails.

## Storage Mounts

By default, the Web form mounts your user workspace at `/home/<username>`. Mount paths must be absolute, cannot contain `..` or `//`, cannot mount `/`, and must have distinct normalized mountpoints.

- **Mount types**: Workspace mounts (`type: 1`, by `subPath`) and dataset mounts (`type: 2`, by dataset ID). Access and shared permissions are enforced by the platform.
- **Persistence**: Only files written to a persistent mount path survive job completion or deletion. The container root filesystem is not persistent, and new image layers or temporary container files are not synced back automatically.
- **Quota checks**: Jobs with no storage mounts skip the storage quota check. When mounts are present, quota check failures block submission.

## Forward Rules and External Access

Forward rules (`forwards`) default to `[]`. Each rule `name` uses 1–20 lowercase ASCII letters and `port` `1–65535` (for example `web:8080`). The process inside the container must listen on `0.0.0.0` and the target port.

Listening on a container port alone does not expose external ingress; see [Ingress Rules](../toolbox/external-access/ingress-rule.md). Add appropriate authentication to any exposed service.
