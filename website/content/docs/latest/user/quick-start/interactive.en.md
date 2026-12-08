---
title: Interactive Jobs
description: Out-of-the-box Jupyter Lab, creation and management of interactive jobs, and related content
---

The **Interactive Jobs** feature provides users with **out-of-the-box Jupyter Lab and Web IDE**. This document aims to explain the creation and management of interactive jobs and related content.

## Creating Interactive Jobs

You can click the **"New Jupyter Lab"** button on the **"Platform Overview"** page or the **"My Jobs" -> "Interactive Jobs"** page to enter the new Jupyter Lab page.

![](./images/inter/start.webp)

On the **"New Jupyter Lab"** page, you can **set various configurations for interactive jobs**:

- Job name
- Job resources (including CPU cores, memory usage, whether to use GPU, and selecting the GPU model to use)
- Container image
- Set data mounting directory
- Add environment variables
- Other options
  - Receive status notifications
  - Enable CPU pinning
  - Target node control (whitelist / blacklist modes)

For detailed rules and defaults covering resources, image architecture, node control, environment variables, startup commands, storage mounts, and port forwarding, see the [Job Configuration Reference](./job-configuration.md).

- **Default mounts and persistence**: Jupyter Lab mounts personal workspace `user` at `/home/<username>` by default (matching its default `workingDir`). Web IDE mounts `user` at `/home/<username>/workspace` and `user/.ssh` at `/home/<username>/.ssh` by default (the `HOME` root `/home/<username>` itself is not mounted as a whole). Persistence always follows the actual configured mount paths; temporary container files are not synced back to shared storage.
- **Storage quota checks**: Personal storage quota is checked only when storage quota is enabled on the cluster and the job includes at least one storage mount. Removing all directory and dataset mounts skips the quota check and proceeds with other submission checks. When mounts are present, exceeded quota or a quota/usage query failure blocks creation and prompts you to retry later or remove all mounts. Before removing mounts, verify that your image, startup command, and working directory do not rely on those files, and arrange another output destination.

![](./images/inter/settings.webp)

You can **import a configuration file** into the interactive job form or **export a configuration file** from configured settings. Below is a Jupyter import example for the current form schema (`20261103`):

```json
{
  "version": "20261103",
  "type": "jupyter",
  "data": {
    "jobName": "jupyter-demo",
    "sysAdminEnabled": false,
    "task": {
      "taskName": "training",
      "replicas": 1,
      "resource": {
        "cpu": 4,
        "memory": 8,
        "gpu": {
          "count": 1,
          "model": "<gpu-resource-name>"
        },
        "network": {
          "enabled": false
        },
        "vgpu": {
          "enabled": false
        }
      },
      "image": {
        "imageLink": "registry.example.com/your-org/jupyter-pytorch:24.08-py3",
        "archs": ["linux/amd64"]
      },
      "shell": "",
      "command": "",
      "workingDir": "/home/<username>",
      "ports": []
    },
    "volumeMounts": [
      {
        "type": 1,
        "subPath": "user",
        "mountPath": "/home/<username>"
      }
    ],
    "tensorboardLogDir": "",
    "envs": [],
    "nodeSelector": {
      "enable": false,
      "mode": "include",
      "nodes": []
    },
    "alertEnabled": false,
    "cpuPinningEnabled": false,
    "forwards": []
  }
}
```

After importing and before submitting, replace the placeholders to match your account and cluster:

- `data.task.image.imageLink` and `archs`: Replace with an accessible image that provides Jupyter Lab and its matching architectures.
- `data.task.resource.gpu.model`: Replace with an available GPU resource name advertised by your cluster (or set `gpu.count` to `0` and omit `model` for CPU-only jobs).
- `data.task.workingDir` and `data.volumeMounts[0].mountPath`: Replace `<username>` with your Crater username (for example, `/home/alice`), keeping `subPath` as the logical root `"user"`.
- `data.tensorboardLogDir`: Leave empty for `/home/<username>/tensorboard-runs/<unique-job-name>`, or enter an absolute path.

You can see that the submitted job has successfully started.

![](./images/inter/success.webp)

## Managing Created Jobs

- Click the job name to navigate to the job details page
- Details: Navigate to the job details page
- Clone: Clone the job using the current job configuration (convenient for users to resubmit jobs with similar configurations)
- Stop: Stop the current job and release the resources it is using

![](./images/inter/options.webp)

Clicking **"Clone"** shows the following page:

![](./images/inter/clone.webp)

You can see that a job with the same configuration as the cloned job is automatically created (auto-filled). Users can make minor adjustments and submit it.

## Job Details Page

The job details page includes basic information such as the job's associated account, creator, job status, creation time, start time, and completion time.

It also provides various ways to monitor and manage the job.

![](./images/inter/detail.webp)

### Job YAML

- Job YAML: Click to view the job YAML file

![](./images/inter/yaml.webp)

### Resource Monitoring

- Resource Monitoring: Click to navigate to the job's Grafana monitoring page

![](./images/inter/monitor.webp)

### Interactive Page

- Interactive Page: Click to navigate to Jupyter Notebook

![](./images/inter/jupyter.webp)

### Terminal

- Terminal: Click to enter the job's Web Terminal

![](./images/inter/terminal.webp)

### External Access

- External Access: Control external access rules for the job. See [Setting External Access Rules](../toolbox/external-access/ingress-rule.md) for details.

![](./images/inter/ingress.webp)

### Logs and Diagnostics

- Logs and Diagnostics: View job logs for fault location and analysis

![](./images/inter/log.webp)
