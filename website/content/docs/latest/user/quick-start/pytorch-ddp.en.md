---
title: PyTorch DDP Distributed Training
description: Configure and submit PyTorch DistributedDataParallel training jobs in Crater using the Volcano pytorch plugin.
audience: user
keywords:
  - Crater
  - PyTorch
  - DDP
  - torchrun
  - distributed training
related:
  - ./job-configuration.md
  - ./batchprocess.md
  - ./tensorflow-ps.md
  - ../toolbox/cli.md
---

Crater PyTorch jobs run with the Volcano `pytorch` plugin (`--master=master --worker=worker --port=23456`) using two task roles: `master` and `worker`. For shared resource, image, mount, and environment rules, see the [Job Configuration Reference](./job-configuration.md).

## Roles and Resource Configuration

- **Replicas**: Keep `master` replicas at `1` (the plugin assigns `RANK=0` to every master Pod, so multiple masters conflict). `worker` defaults to `1` and can be scaled as needed.
- **Per-Pod resources and gang scheduling**: Resources are configured per Pod and summed across all `master` and `worker` replicas. The backend sets `minAvailable` to the total replica count, so the job starts only when resources are sufficient for all Pods.
- **Consistent environment**: Both `master` and `worker` roles must mount the required code and data, use compatible image architectures, and have matching Python dependencies.

## Injected Environment Variables

Per [Volcano v1.10.0 `pytorch.go`](https://github.com/volcano-sh/volcano/blob/v1.10.0/pkg/controllers/job/plugins/distributed-framework/pytorch/pytorch.go), which matches the repository's recommended deployment version (with identical core `RANK`/`WORLD_SIZE` injection in v1.13.0), the plugin injects:

| Variable | Description |
| --- | --- |
| `MASTER_ADDR` | DNS name of the `master` Pod |
| `MASTER_PORT` | `23456` |
| `WORLD_SIZE` | Total `master + worker` replicas (**Pod count**, not total GPU processes across all Pods) |
| `RANK` | `0` on `master`; `worker index + 1` on `worker` |

Crater does not inject `LOCAL_RANK` automatically. A launcher such as `torchrun` (`python -m torch.distributed.run`) assigns local process ranks and process-level `WORLD_SIZE` / `LOCAL_RANK` inside each Pod: with `1` process per Pod, total processes equal the Pod count; with `g` processes per Pod (`--nproc-per-node=g`), total processes equal `Pod count * g`. Check your cluster's deployed Volcano plugin behavior if it runs a different version.

## Startup Command Example

On the Web form, both `workingDir` and `command` are unset by default on `master` and `worker`. When `command` is set, the backend runs `[sh, -c, command]` as `root` (`RunAsUser: 0`, unless `shell` is specified in API requests); when `command` is empty, the image's default entrypoint is preserved.

Before submitting, use an image with Python and PyTorch installed, and prepare `/workspace/train.py` on persistent storage with `torch.distributed` initialization, `DistributedDataParallel`, `DistributedSampler`, and checkpoint saving. Set `workingDir` to `/workspace` on both `master` and `worker` and enter the same startup command:

```bash
python -m torch.distributed.run \
  --nnodes="$WORLD_SIZE" --nproc-per-node=1 \
  --node-rank="$RANK" --master-addr="$MASTER_ADDR" \
  --master-port="$MASTER_PORT" /workspace/train.py
```

- **Multiple GPUs per Pod**: To launch `g` processes per Pod, set `--nproc-per-node=g` and allocate at least `g` GPUs per Pod. Do not count GPUs inside one Pod as extra `worker` replicas.
- **Verification status**: Startup argument expansion, form fields, and the Volcano `pytorch` plugin environment contract are verified; full distributed training has not been executed on a cluster.

## Lifecycle and Inspection

When `master` completes, the overall job is marked complete; if `master` fails, the job terminates. Save outputs and checkpoints to a persistent mount path before exit.

Use the CLI to inspect job status, events, logs, and injected environment variables:

```bash
crater job get JOB
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
