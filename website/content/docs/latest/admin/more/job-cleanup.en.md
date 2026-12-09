---
title: Job Cleanup Policies, Locks, and CronJob Configuration
description: Learn how Crater administrators configure low-GPU-utilization, long-running, and waiting-timeout cleanup policies, job locks, alert deduplication, and execution auditing
audience: admin
keywords:
  - Job Cleanup
  - Low GPU Utilization
  - Job Lock
  - Scheduled Policy
  - CronJob
related:
  - ./scheduler-extender.mdx
  - ../../user/quick-start/job-lifecycle.md
---

This guide explains how administrators configure and operate automated job cleanup policies on the **Scheduled Policy** page (`/admin/cronjobs`), including eligibility rules, lock protection, alert notifications, execution guards, and audit history.

## 1. Scheduled Policy Overview

Under **Scheduled Policy**, tasks are organized into two tabs:

- **Job cleanup (`cleaner_function`)**: Four cleanup policies, all seeded as **Suspended** by default with an initial schedule of every 5 minutes (`*/5 * * * *`):
  - `clean-low-gpu-util-job` (Clean up jobs with low GPU utilization)
  - `clean-long-time-job` (Clean up jobs past their runtime limits)
  - `clean-waiting-jupyter` (Clean up Jupyter jobs queued too long)
  - `clean-waiting-custom` (Clean up custom jobs queued too long)
- **System checks (`patrol_function`)**: `aggregate-resource-usage-daily`, plus two feature-gated jobs—`trigger-gpu-analysis-job` (visible and enableable only when GPU analysis is enabled in system settings) and `biling-base-loop` (visible and enableable only when billing is enabled and active).

## 2. Cleanup Policy Conditions and Rules

> The parameter values below are initial seeded defaults. Scheduled runs and manual **Execute Now** runs always use the policy parameters currently saved on each card.

### Low GPU Utilization (`clean-low-gpu-util-job`)

Initial defaults: `util = 0` (%), `timeRange = 90` (minutes), `waitTime = 30` (minutes).

- **Two observation windows**:
  - **Reminder window (`timeRange`)**: Looks back `timeRange` minutes from execution time; matching jobs with alerts enabled receive a reminder email.
  - **Cleanup window (`timeRange + waitTime`)**: Looks back `timeRange + waitTime` minutes from execution time; jobs still matching across this longer window are deleted.
- **Any-GPU rule**: For a running GPU job, as long as **any single GPU on any running Pod** has complete coverage across the window with maximum observed utilization `<= util`, the job triggers reminder or deletion—even if other GPUs or Pods on the same job have insufficient samples.
- **Sample coverage & `insufficient_gpu_data`**: Queries Prometheus `DCGM_FI_DEV_GPU_UTIL`, requiring at least **90%** of expected scrapes (minimum 2 samples), fresh samples at both window boundaries, and an observation start no earlier than the current Pod's creation timestamp:
  - **Only when no reliable low-utilization evidence is found AND observation is incomplete** (e.g., a Pod is not running/terminating, or fewer GPUs have valid coverage than requested) is the job skipped as `insufficient_gpu_data` without deleting or resetting reminder status;
  - If a previously reminded job shows complete coverage above the threshold on all requested GPUs in the latest reminder window, its reminder deduplication resets so future idle episodes can trigger a fresh reminder.

### Long-Running Jobs (`clean-long-time-job`)

Initial defaults: `batchDays = 4` (days), `interactiveDays = 4` (days). At least one must be configured and `> 0`.

- **Scope & unconfigured categories**: Applies to `Running` jobs. Jupyter and WebIDE use `interactiveDays`; all other job types use `batchDays`. **If either category field is left unconfigured (unset or `0`), jobs in that category are not cleaned**.
- **Reminder & deletion**: Reminders are sent in the **24-hour** window before the limit (`timeout - 1 day` up to `timeout`) for jobs with alerts enabled. Jobs whose runtime strictly exceeds `timeout` are deleted and released.

### Queued Too Long (`clean-waiting-jupyter` / `clean-waiting-custom`)

Initial default: `waitMinitues = 5` (minutes).

- Selects unlocked `Pending` jobs of the policy's type created earlier than `now - waitMinitues` (**already-locked jobs are filtered out during initial selection** and do not appear in execution records).
- Checks each Pod's `PodScheduled` condition before deletion: **only jobs with unscheduled Pods are deleted**. Jobs whose Pods are already scheduled (for example, pulling images) are skipped with `already_scheduled`.

## 3. Job Locks, Extensions, and Notification Rules

### Lock Protection

- **Lock skipping & record behavior**: `clean-low-gpu-util-job` and `clean-long-time-job` record `job_locked` when skipping locked running jobs. For `clean-waiting-*`, because locked jobs are excluded in the initial query, `job_locked` is only recorded if a job becomes locked between initial selection and the pre-delete re-check.
- **Pre-delete re-verification**: Before deleting any job, the cleaner re-verifies lock status, job phase, and the live cluster object so a job that was just locked, changed phase, or recreated is never deleted by mistake (recorded as `job_locked` or `job_changed`).
- **Administrator actions**:
  - In **Job Management**, administrators can **Lock**, **Extend**, or **Unlock** non-terminated jobs for a finite duration or permanently (extending an existing finite lock adds onto the later of `now` or the current expiration).
  - In **Approval Orders**, administrators can **Approve and Lock** user-submitted job lock requests (defaulting to the requested hours if no custom duration is provided; requests of 1 to 12 hours are auto-approved if the user has no system auto-approved job lock order in the past 48 hours).

### Notification and Deduplication

- Reminder and deletion emails are sent only when the `email` user field is enabled, the user has an email address configured, and alerts are enabled on the job (otherwise skipped as `notification_disabled` or `no_email`).
- Repeated reminders of the same alert type are deduplicated (`already_notified`), except when low-GPU utilization recovers and resets the reminder state.
- When an administrator runs **Execute Now** while the policy's automatic schedule is paused, reminder emails explicitly inform the user that automatic cleanup is currently paused.

## 4. CronJob Configuration, Concurrency Guard, and Audit Records

### Editing Policies and Manual Runs

- Select **Edit policy** on any card to toggle **Run automatically** (`Idle` vs. `Suspended`), update the **Schedule (Cron)** (supporting standard 5-field Cron syntax and optional `CRON_TZ=` / `TZ=` prefixes, otherwise using the server timezone), and edit policy thresholds.
- **Manual run**: The four job-cleanup policies include an **Execute Now** button; even while a policy is paused, clicking **Execute Now** runs against the currently saved parameters and deletes jobs matching the cleanup conditions.

### Single-Policy Guard, Timeouts, and Execution History

- **Mutual exclusion per policy**: Only one run of a given cleanup policy can execute at a time (whether triggered by schedule, manual **Execute Now**, or parameter-specified CLI run). Concurrent triggers for the same policy are rejected immediately with a prompt to inspect Execution Records.
- **Execution timeouts**: Server-side cleanup execution has a **2-minute** timeout (with a **150-second** browser/ingress timeout for manual runs). If the request times out in the UI, inspect the **Execution Records** table below for live or final results.
- **Audit trail**: Every execution persists trigger type (`scheduled`, `manual`, `ad_hoc`), operator, effective parameters, status (`running`, `success`, `partial`, `failed`, `canceled`), and per-job outcomes (`deleted`, `reminded`, `skipped`, `failed`), with JSON copy and age-based record cleanup.
