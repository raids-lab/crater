---
title: TensorFlow PS Distributed Training
description: Configure and run TensorFlow Parameter Server (PS) jobs in Crater using the Volcano env and svc plugins.
audience: user
keywords:
  - Crater
  - TensorFlow
  - Parameter Server
  - TF_CONFIG
  - distributed training
related:
  - ./job-configuration.md
  - ./pytorch-ddp.md
  - ./batchprocess.md
  - ../toolbox/cli.md
---

Crater TensorFlow PS jobs enable the Volcano `env` and `svc` plugins—**not** the Volcano `tensorflow` plugin. Jobs define two roles: `ps` (stores and updates parameters) and `worker` (executes training steps). For shared resource, image, and mount rules, see the [Job Configuration Reference](./job-configuration.md).

## Roles, Ports, and Resources

- **Roles and replicas**: Task names are `ps` and `worker`, each defaulting to `1` replica. Resources are specified per Pod, and scheduler `minAvailable` sums all `ps` and `worker` replicas. For example, `ps` (1 × 1 CPU / 2 GiB) + `worker` (2 × 4 CPU / 8 GiB / 1 GPU) requests `9 CPU / 18 GiB / 2 GPUs`.
- **Internal port**: This example uses port name `tfjob` and port `2222` for each role. Make the training service listen on that port; adjust both the port configuration and launcher when choosing another port.

## Environment Discovery and `TF_CONFIG`

Crater does not construct `TF_CONFIG`. Your startup script must build it per role and task index using the files and variables supplied by Volcano:

| Source | Content |
| --- | --- |
| `VC_TASK_INDEX` | Pod index within the role (`0..replicas-1`) from the Volcano `env` plugin (legacy `VK_TASK_INDEX` has the same value) |
| `/etc/volcano/ps.host` | Line-separated hostnames of `ps` Pods mounted by the Volcano `svc` plugin |
| `/etc/volcano/worker.host` | Line-separated hostnames of `worker` Pods mounted by the Volcano `svc` plugin |

Place a bootstrap wrapper such as `/workspace/bootstrap.py` on shared storage, set `workingDir` to `/workspace`, and ensure both roles share the code, mounts, and compatible image architecture:

```python
import json
import os
import pathlib
import runpy
import sys

role = sys.argv[1]
ps_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/ps.host").read_text().splitlines() if h]
worker_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/worker.host").read_text().splitlines() if h]

tf_config = {
    "cluster": {"ps": ps_hosts, "worker": worker_hosts},
    "task": {"type": role, "index": int(os.environ["VC_TASK_INDEX"])},
}
os.environ["TF_CONFIG"] = json.dumps(tf_config)
print("TF_CONFIG=" + os.environ["TF_CONFIG"], flush=True)
runpy.run_path("/workspace/train.py", run_name="__main__")
```

Run `python /workspace/bootstrap.py ps` on `ps` and `python /workspace/bootstrap.py worker` on `worker`. Both roles leave `workingDir` and `command` unset by default; when `command` is provided, the backend executes `[sh, -c, command]` as `root` (`RunAsUser: 0`).

## Framework Compatibility and TensorBoard Notes

- The training entry point must implement TensorFlow distributed training for the `ps` / `worker` topology and read cluster addresses and roles from `TF_CONFIG`.
- When logging TensorBoard summaries, `worker-0` (`task.type == "worker"` and `task.index == 0` in `TF_CONFIG`) acts as chief and writes global events to `TENSORBOARD_LOGDIR`, avoiding duplicate writes from `ps` or other workers.
- Some TensorFlow versions or topologies require a separate `coordinator` task not provided by this two-role form; choose a training entry point matching the `ps` + `worker` topology, or submit a separate job specification when a dedicated coordinator is required.
- **Verification status**: `TF_CONFIG` generation in `bootstrap.py`, form fields, and the backend `env`/`svc` plugin contract are verified; full TensorFlow training has not been executed on a cluster.

## Lifecycle and Troubleshooting

Completion of the `worker` task marks the overall job complete; save checkpoints and outputs to persistent storage before exit. Read the bootstrap’s `TF_CONFIG` from job logs. `job exec -- env` shows the initial container environment, not variables set later inside another Python process.

```bash
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
