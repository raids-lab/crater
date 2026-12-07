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

If your job does not require shared storage, you can remove all file-directory and dataset mounts before submitting it. Jobs without storage mounts skip the storage quota check and continue with other creation checks even if the personal directory is full or the quota query fails. For jobs with mounts, a quota or usage query failure prevents creation and suggests retrying later or removing all mounts; it does not necessarily mean that the Ceph cluster has failed. Before removing mounts, ensure that the image, startup command, and working directory do not depend on those files, and arrange another way to save outputs. Temporary container files are not automatically saved to shared storage.

![](./images/inter/settings.webp)

Various settings for interactive jobs can be done by **importing a configuration file**. Jobs that have already been set up can also be **exported as a configuration file**, as shown in the following example:

```json
{
  "version": "20260922",
  "type": "jupyter",
  "data": {
    "jobName": "DL-bench-test",
    "task": {
      "taskName": "training",
      "replicas": 1,
      "resource": {
        "cpu": 2,
        "memory": 8,
        "gpu": {
          "count": 1,
          "model": "nvidia.com/a100"
        },
        "network": {
          "enabled": false
        },
        "vgpu": {
          "enabled": false
        }
      },
      "image": {
        "imageLink": "harbor.act.buaa.edu.cn/crater-images/nvidia-pytorch:24.08-py3",
        "archs": ["linux/amd64"]
      },
      "shell": "",
      "command": "",
      "workingDir": "/home/liuxw24",
      "ports": []
    },
    "volumeMounts": [
      {
        "type": 1,
        "subPath": "liuxw24",
        "mountPath": "/home/liuxw24"
      }
    ],
    "envs": [],
    "nodeSelector": {
      "enable": false,
      "mode": "include",
      "nodes": []
    },
    "alertEnabled": true,
    "cpuPinningEnabled": false,
    "forwards": []
  }
}
```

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
