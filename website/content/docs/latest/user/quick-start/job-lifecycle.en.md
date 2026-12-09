---
title: Job Lifecycle and Queue Troubleshooting
description: Understand job admission vs. queueing, UI lifecycle stages, lock extensions, billing, and troubleshooting in Crater
audience: user
keywords:
  - Job Lifecycle
  - Admission
  - Queue Board
  - Job Status
  - Job Lock
  - Billing
related:
  - ./job-configuration.md
  - ./interactive.md
  - ./batchprocess.md
  - ../file/file.md
---

This guide explains the full lifecycle of a Crater job—from pre-submission validation and queue scheduling to UI lifecycle stages, lock extensions, billing, and troubleshooting.

## 1. Submission Checks: Rejected vs. Queued

When you submit a job, Crater validates the request before handing it off to the cluster scheduler. **If pre-submission checks fail, the job is rejected immediately and never enters the queue.** Once accepted, the job enters cluster scheduling and only waits in the queue if resources or scheduling policies are temporarily constrained.

### Rejected at Submission (No Job Created)

Common reasons a submission is rejected before entering the queue include:

- **Storage quota exceeded or lookup failure**: Checked only when CephFS storage quota is enabled and the job includes at least one storage mount. If personal storage usage has reached the quota or the quota/usage lookup fails, submission is blocked. Check usage in **File Management** or remove all storage mounts and resubmit if shared storage is unneeded.
- **Permission, balance, or pre-creation limits**: Submissions are blocked if you lack job submission permission, hit interactive job count limits, have unverified email when alert verification is enabled, or—when billing is enabled and active—both the account's free balance and your extra balance are `<= 0`. Check the submission error message or the balance card at the top of **Platform Overview**.
- **No valid placement under current nodes and constraints**: Submission checks whether replicas can be placed based on current cluster node states, node affinity (such as target node control and image architecture constraints), taints/tolerations, and per-node allocatable capacity. If no valid placement is found under current nodes and constraints, creation is rejected immediately. Inspect available nodes and resources under **Overview -> Nodes** or via `crater resource ls`, then adjust resource requests or node filters.
- **Per-job request exceeds your queue limit**: Checked **only when an administrator has enabled queue quota and configured valid limits for the current queue**. If a single job's request already exceeds your per-user limit in that queue, submission is rejected immediately. Check queue status under **Overview -> Account Queue** or confirm limits with your administrator.

### Accepted and Waiting in the Cluster

If all submission checks pass, the job is created and handed to the Volcano scheduler. **Only when the cluster has deployed the Crater scheduler extender and an administrator has enabled it** do Crater's queue quota (when active and configured for the queue) and timeout-blocking rules participate in enqueue admission. When the extender is not enabled, Volcano's built-in plugins schedule the job directly.

## 2. UI Job Stages and Statuses

After submission succeeds, the UI surfaces the following user-visible stages:

| UI Stage | Meaning and Notes |
| --- | --- |
| **Created / Awaiting admission** | Submitted to the cluster and awaiting initial status sync, or waiting for per-user queue quota, timeout blocking, or queue conditions before entering the queue |
| **Queued** | Admitted to the queue and waiting for cluster nodes that satisfy resource and scheduling constraints |
| **Starting** | Nodes are allocated and Pods are being created, pulling container images or starting containers |
| **Running** | Containers are running (including transitional restart or shutdown phases); monitoring and active billing rules apply |
| **Finished** (Completed / Failed / Terminated / Aborted) | The job process lifecycle has ended, and data written to persistent storage mounts is preserved; actual compute resource release depends on cluster Pod reclamation progress—verify on the job detail **Pod list** or platform **resource pages** |
| **Stopped / Released** | Manually canceled or stopped, or stopped/released by automatic cleanup policies while preserving metadata for review or cloning; automatic cleanup displays **Stopped** or **Released** depending on the cleanup reason and job stage, and resource release likewise depends on cluster reclamation progress |

### Retention Boundaries for Logs, Events, and Diagnostics

- **Persisted historical records**: After a job finishes, Crater retains job records, persisted historical events, container termination states (exit code, reason, and signal), and summary resource metrics (such as memory limit/peak and max GPU utilization) in the database for post-mortem inspection.
- **Live Pods and container logs**: The **Events** tab reads live Kubernetes Job/Pod events when available and falls back to persisted database events after cluster events expire. By contrast, inspecting live Pods (**Basic Info**, hidden 3 days after completion) and viewing/streaming container logs depends on the Pod still existing in Kubernetes. Once Pods are garbage-collected or a job is stopped, released, or deleted, container logs can no longer be read from this entry point; inspect logs promptly and save critical output to persistent storage mounts.

## 3. Queue Scheduling, Per-User Quota, and Timeout Blocking

When the Crater scheduler extender is deployed and enabled by an administrator, **Awaiting admission** or **Queued** jobs may be held before admission for the following common conditions and reason codes:

- **Insufficient personal quota (`QueueQuotaExceeded`)**: When queue quota is enabled by an administrator with valid limits configured for the current queue, admission holds if the candidate job's request plus your currently admitted, unfinished jobs in the same queue exceeds your per-user queue limit.
- **Waiting behind a timed-out job (`BlockedByTimedOutJob`)**: An earlier job in the same queue with overlapping resource domain and node constraints has waited past its tolerance threshold, so newer jobs hold behind it to prevent queue-jumping (timed-out jobs that are themselves blocked by personal quota or queue capacity do not block others).
- **Request exceeds queue capacity (`ExceedsQueueCapability`)**: The job's minimum request exceeds the capacity of the target queue or an ancestor queue.

Inspect waiting jobs under **Overview -> Account Queue**:
- Filter with **Only mine** and switch between **By stage** (**Awaiting admission** vs. **Admitted**) and **By time** (oldest submitted first).
- The **Awaiting admission** lane displays the **latest recorded blocking reason** for each job (also visible in job **Events**). When a job's hold reason changes, the extender records a new Warning event immediately; while the same hold reason persists, it re-records that event every **5 minutes**.

## 4. High-Frequency Lifecycle Operations

### Job Lock and Extension Requests

If a **Running** job on ready nodes is at risk of automatic cleanup (for long runtime or low GPU utilization), open the job's actions menu and select **Request Lock**:

- **Submission requirements**: Specify a lock duration of at least 1 hour and provide a reason.
- **Auto-approval rule**: A job lock request of **1 to 12 hours** is automatically approved by the system if you have **no system auto-approved job lock order in the past 48 hours**. Requests longer than 12 hours, or submitted within 48 hours of an earlier auto-approved job lock order, go to administrator review.
- **Editing, withdrawing, and extension timing**:
  - While an order remains **Pending**, the creator can edit or withdraw/cancel it (for example, via `crater order edit <id>` or `crater order cancel <id>`).
  - When an administrator approves a job lock order, the system approves the order and locks the job together (for the requested hours by default, or an admin-specified duration).
  - Extending an existing finite lock starts from **the later of the current time and the existing lock expiration**.
- **Tracking**: Check approval status under **More -> My Orders** or the **Related Orders** tab on the job detail page. Administrators can also lock, extend, or unlock non-terminated jobs directly.

### Billing and Balance

When billing is enabled and active:
- **Preview vs. settlement**: During job creation, the resource form displays a **theoretical hourly price preview** (form unit: **points/unit/hour**, with CPU in cores, memory in GiB, and GPU in the selected resource unit) along with the per-job free duration (resources priced at `0.00` are free). This preview is a pre-submission estimate separate from final billing; **actual consumption is determined by platform settlement records**. Once running, after subtracting any per-job free duration, periodic settlement accrues **when running periodic settlement is enabled**, and final settlement is triggered when the job ends.
- **Where to view prices, quotas, and bills**:
  - **Web UI**: Resource price preview in the job creation form, the balance summary badge in the top bar of **Platform Overview** (free balance, extra balance, and next reset time), and **Accumulated Cost** in job lists and the job detail page (plus account/member quota views for account or platform administrators).
  - **CLI**: `crater billing prices` (or `crater resource prices`) for unit prices, `crater context quota` for current account quotas, `crater billing summary` (or `crater context billing`) for balances and periodic issuance, and `crater billing jobs` / `crater billing job <name>` for job billing records.
- **Insufficient balance behavior**:
  - **Submission**: Creation is blocked when both the account's period free balance and your personal extra balance are `<= 0`.
  - **Running settlement**: Settlement deducts from period free balance first, then extra balance; if both run out while a job is already running, the remaining charge is recorded as negative balance (debt) in the period free balance. **Running jobs are not automatically stopped for insufficient balance**, though new submissions in that account remain blocked until balance becomes positive or you switch accounts.

### Cancel, Stop, Delete, and Clone

- **Cancel**: Available for jobs not yet running (**Created / Awaiting admission / Queued / Starting**) to leave the queue and trigger cluster resource cleanup.
- **Stop**: Available for **Running** jobs to terminate execution and trigger compute resource reclamation; the status changes to **Stopped** while keeping metadata for review or cloning.
- **Delete**: Available for finished, stopped, or released jobs to remove the job record (data in persistent storage mounts is preserved).
- **Save Image & Clone**: Clone any job to resubmit with the same settings; interactive and custom single-node jobs can also save the running container as a private image when snapshots are enabled on the node.

## 5. Quick Troubleshooting Guide

| Symptom / Status | Common Cause | Where to Check | Next Step |
| --- | --- | --- | --- |
| Rejected for storage quota | Personal space reached CephFS quota, or quota provider unavailable | Submission error message | Clean up personal files and retry; or remove all storage mounts if shared storage is unneeded |
| Rejected for insufficient balance | Billing active with both free and extra balances `<= 0` | Billing block dialog | Ask an administrator to grant balance, wait for periodic reset, or switch to a funded account |
| Rejected by admission or queue limit | No placement found under current nodes/constraints, or single job exceeds configured queue limit | Submission error; **Overview -> Nodes** | Adjust resource requests, relax node selectors, or check queue limits |
| Stuck in **Awaiting admission** | `QueueQuotaExceeded`, `BlockedByTimedOutJob`, or `ExceedsQueueCapability` (with Extender enabled) | **Overview -> Account Queue**; Job **Events** | Wait for active jobs/timed-out blocker to clear, or reduce requested resources |
| Stuck in **Queued** | Admitted to queue, waiting for free cluster nodes | **Overview -> Account Queue** / **Nodes** | Check node and GPU availability; adjust GPU count/type or resubmit later |
| Stuck in **Starting** or quick **Failed** | Image pull error, startup command failure, mount error, or OOM | Job detail **Basic Info** (Pods), **Events**, termination states | Inspect Pod status, container logs before Pod cleanup, and events; fix settings and clone to rerun |
| Cleanup alert while **Running** | GPU utilization below threshold or runtime nearing limit | Alert email; Job detail page | Verify GPU usage in your workload or submit a **Request Lock** extension order |
