---
name: crater-cli-admin-job
version: 0.3.1
description: "Use Crater CLI as a platform administrator to diagnose queue backlogs across accounts, list and manage jobs, and execute commands in running jobs."
metadata:
  requires:
    bins: ["crater"]
  cliHelp: "crater admin job --help"
---

# Crater CLI Admin Job

Use this skill when the user asks for administrator job operations from the CLI. Administrator commands use the `crater admin job ...` prefix. Do not use `--admin` on ordinary `crater job ...` commands.

**CRITICAL — Before doing anything else, MUST read `crater-cli-shared` (possible path: [`../crater-cli-shared/SKILL.md`](../crater-cli-shared/SKILL.md)) for global options, non-interactive use, errors, confirmation, and secret handling.**

## Command Map

- List admin-visible jobs: `crater admin job ls [--search TEXT] [--page N] [--page-size N] [--all-pages]`
- Read the platform-wide queue: `crater admin job queue --json --no-interactive`
- Read the queue for a numeric account ID: `crater admin job queue --account ID --json --no-interactive`
- Open a shell or execute a command in a running job: `crater admin job exec <jobName> [--pod POD] [-c CONTAINER] [-i] [-t] [--env-mode user|container] [-- COMMAND [ARG...]]`
- Delete a job as admin: `crater admin job delete <jobName>`
- Lock cleanup: `crater admin job lock <jobName> [--permanent | --days N | --hours N | --minutes N]`
- Unlock cleanup: `crater admin job unlock <jobName>`
- Toggle low-usage keep state: `crater admin job keep <jobName>`
- Cleanup jobs: `crater admin job clean waiting-jupyter|waiting-custom|long-running|low-gpu ...`

## Safe Defaults

Use `crater admin job ls --search <text> --json --no-interactive` before destructive actions to confirm the exact backend `jobName`. The list defaults to 15 records per page (maximum 200); follow `data.pagination`, or use `--all-pages` only when the complete admin-visible set is required. User-facing display names are not always accepted by job APIs.

The admin list uses server pagination and server-supported search/status/type/node/sort filters. When `--owner`, `--from`, or `--to` is present, the CLI fetches all candidate server pages, applies local filters, and re-paginates. Pagination and filter problems are aggregated in one `usage_error`; inspect `context.issues`.

Admin exec requires a platform administrator login and backend API v10 or later. Use `crater compatibility` to check version compatibility. Run only the commands the user authorizes in the requested job. Resolve the exact platform job name and owner with `crater admin job ls` when the target is uncertain.

Do not pass negative durations or cleanup thresholds. `lock` requires `--permanent` or at least one positive duration field. Cleanup commands require `--yes` for non-interactive use. Long-running cleanup requires both positive day thresholds; low-GPU cleanup requires positive lookback and wait minutes, with utilization between 0 and 100.

## Diagnose an Account Backlog

Use a platform administrator login. Query the platform snapshot to identify an account's `accountId` if needed, then filter with that numeric ID. The filter keeps the snapshot's `observedAt` and `reasonsAvailable` and leaves the active CLI account context in place.

```bash
crater admin job queue --account 7 --json --no-interactive
```

Read `data.queue.jobs` and summarize the count, stages and oldest observed job ages. `observedAt` is the server snapshot time. Subtract each usable `createdAt` (job creation time) from it, with a floor of zero. An empty array describes only the selected scope at that observation. Assess cluster capacity separately.

Read `phase` as a scheduling stage. `Init` is an unrecorded job status, `Pending` is waiting for admission and includes legacy prequeue records, and `Inqueue` is admitted and waiting for placement. Read job status, PodGroup phase and Pod phase from their own detail fields. Keep unfamiliar `reason` codes verbatim. `reasonsAvailable=false` means the lookup is incomplete. An absent reason leaves the cause unknown, including when `reasonsAvailable=true`.

Use the exact `jobName` from the queue row to inspect a job across accounts with the platform administrator login. Read its requested resources, status and available scheduling events.

```bash
crater job get vcjob-carol-ddp --json --no-interactive
crater job events vcjob-carol-ddp --json --no-interactive
```

If the evidence points to an admission quota, `crater admin queue-quotas --json --no-interactive` can show configured limits for the queue named in the job detail. For placement context, `crater node ls --json --no-interactive` uses the active account's node view. Compare it only if that view is relevant to the job. Use the event evidence to explain the delay and report gaps when the cause cannot be confirmed.

## Common Workflows

List a user's jobs as admin:

```bash
crater admin job ls --user alice --page-size 15 --json --no-interactive
```

Open the task user's login shell from a local terminal, or run an explicit command after `--` for scripted use.

```bash
crater admin job exec jpt-alice-abcde
crater admin job exec jpt-alice-abcde --json --no-interactive -- uname -m
```

Select `--pod` or `--container` explicitly when there are multiple candidates. For task user environment, stdin, TTY, and exit status behavior, see [Crater CLI job execution](../crater-cli-job/references/crater-cli-job-execution.md).

Use `crater admin operation-logs --operation-type AdminJobExec --json --no-interactive` to inspect accepted administrator exec requests and their targets.

Delete a job as admin:

```bash
crater admin job delete jpt-alice-abcde --yes --json --no-interactive
```

Lock a job for cleanup protection:

```bash
crater admin job lock jpt-alice-abcde --days 1 --json --no-interactive
```

Clean low GPU usage jobs:

```bash
crater admin job clean low-gpu --time-range 90 --wait-time 30 --util 10 --yes --json --no-interactive
```
