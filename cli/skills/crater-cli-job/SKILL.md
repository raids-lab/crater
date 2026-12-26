---
name: crater-cli-job
version: 0.7.0
description: "Use Crater CLI to inspect jobs, diagnose scheduling waits, create and clone jobs with template overrides, connect to, execute commands in, stop, and snapshot jobs."
metadata:
  requires:
    bins: ["crater"]
  cliHelp: "crater job --help"
---

# Crater CLI Job

Use this skill to operate Crater jobs, create or clone jobs with template overrides, or diagnose scheduling waits in the active account. Use the `crater-cli-admin-job` skill for platform-wide or administrator account investigations.

**CRITICAL — Before doing anything else, MUST read `crater-cli-shared` (possible path: [`../crater-cli-shared/SKILL.md`](../crater-cli-shared/SKILL.md)) for global options, non-interactive use, errors, confirmation, and secret handling.**

For complex creation overrides or reuse across users/clusters, use `job create TYPE ... --preview --json` to inspect the final request before submission. Read [template and preview guidance](references/crater-cli-job-templates.md) for source formats, redaction and option constraints. Preview never creates a job; remove both `--preview` and `--show-sensitive` to submit after inspection within the user's authorization.

## Command Map

- List jobs: `crater job ls [--search TEXT] [--page N] [--page-size N] [--all-pages]`
- Read the active account queue: `crater job queue --json --no-interactive`
- Read the signed-in user's queued jobs in that account: `crater job queue --mine --json --no-interactive`
- Detail surfaces: `crater job get|events|yaml|template <jobName>`
- Pod list: `crater job pods <jobName> [--status STATUS] [--search TEXT] [--page N] [--page-size N] [--all-pages]`
- Logs: `crater job logs <jobName> [--pod POD | --all-pods] [-c CONTAINER | --all-containers]`
- Access helpers: `crater job token <jobName>`, `crater job secret <jobName>`, `crater job ssh <jobName>`
- Connect directly: `crater job ssh <jobName> --connect [--user USER] [--identity-file FILE]`
- Open a user shell: `crater job exec <jobName>`
- Execute argv: `crater job exec <jobName> [--pod POD] [-c CONTAINER] [--json] [--env-mode user|container] -- COMMAND [ARG...]`
- Lifecycle helpers: `crater job snapshot <jobName>`, `crater job alert <jobName>`, `crater job delete <jobName>`
- Create interactive jobs: `crater job create jupyter|webide ...`
- Create custom jobs: `crater job create custom ...`
- Create distributed jobs: `crater job create tensorflow|pytorch --file request.json` or use a template source below.
- Create from an exported template: `crater job create TYPE --from-template template.json [overrides]`
- Clone a saved job configuration: `crater job create TYPE --from-job JOB [overrides]`

Template sources support `custom`, `jupyter`, `webide`, `pytorch`, and `tensorflow`. Read [references/crater-cli-job-templates.md](references/crater-cli-job-templates.md) before exporting, restoring, or cloning templates. A template is not the API request accepted by `--file`; cloning uses `--from-job`, not a separate `job clone` command.

## Safe Defaults

Use `crater job ls --search <text> --json --no-interactive` before destructive actions to confirm the exact `jobName`. The list defaults to page 1 with 15 records (maximum page size 200); follow `data.pagination` rather than assuming the first page is complete. User-facing display names are not always accepted by job APIs.

Job list pagination is server-side. When `--owner`, `--from`, or `--to` is used, the CLI fetches all candidate server pages, applies those local filters, and re-paginates the filtered result. `--all-pages` starts at the first server page and omits `data.pagination`.

`job get|pods|logs|events|yaml` locate resources through the job API and preserve the backend's real namespace. Direct `crater pod ...` diagnostics require an explicit namespace; `crater node pods` requires either `--namespace` or `--all-namespaces`. Do not invent a fixed namespace for either path.

For create commands, validate resource values before calling the platform. Ordinary flags and templates use non-negative integer CPU cores and integer GiB memory (`--cpu 4 --memory 8`, without a unit suffix); GPU counts must not be negative and task replicas must be positive. Ordinary custom/Jupyter/WebIDE creation automatically saves a reusable template; there is no `--template` flag. Advanced API quantities and arbitrary label selectors require `--file`, which does not generate a missing template. Workspace mounts use `subPath:mountPath`; dataset mounts use `datasetID:mountPath`; forwards use `name:port`.

Jupyter/WebIDE created from flags or templates reject the combination of GPU count > 0, CPU ≤ 2 cores, and memory ≤ 4 GiB. Increase CPU or memory explicitly; see [template guidance](references/crater-cli-job-templates.md) for boundaries and resource error handling.

For Jupyter/WebIDE access commands, the returned token or password is sensitive. Prefer JSON only when the next tool needs structured fields, and avoid echoing secrets into logs or issue bodies.

For connection and execution workflows, read [references/crater-cli-job-execution.md](references/crater-cli-job-execution.md). Execute only commands authorized by the user; container commands can modify files and processes. `exec` works independently of CPU architecture and accelerator vendor. Use `uname -m` or other image-provided tools for general diagnostics; use vendor-specific tools only when relevant to the actual hardware.

## Job Status

`crater job ls --status` accepts `Prequeue`, `Pending`, `Running`, `Restarting`, `Completing`, `Completed`, `Aborting`, `Aborted`, `Terminating`, `Terminated`, `Failed`, `Deleted`, `Freed` and `Cancelled`. `crater job pods --status` filters pods instead and takes `Pending | Running | Succeeded | Failed | Unknown`.

- `Pending`: the job is waiting to run. Check the optional `podGroupPhase` in the job details for admission or placement context. Use job status values for `job ls --status` and Pod phases for `job pods --status`.
- `Running`: the job's pods are running. `Completed` and `Failed` are the final results; `Aborted` and `Terminated` mean volcano stopped the job by policy or on request. `Restarting`, `Completing`, `Aborting` and `Terminating` are the transitions into those states.
- `Deleted`: stopped by the user; resources are released and the record is kept. `Freed`: released automatically after long idle resource usage.
- `Prequeue`: only jobs submitted before the scheduler extender upgrade that are still being handed to the cluster; new jobs never enter it. `Cancelled`: accepted by the filter for historical records; the current backend does not produce it.

## Queue Snapshots

Read `data.queue.jobs` from stdout. A row's `phase` describes scheduling: `Init` when a job status has yet to be recorded, `Pending` while waiting for admission (including legacy prequeue records), and `Inqueue` after admission while waiting for placement. Keep this separate from `data.job.status`, the optional `data.job.podGroupPhase`, and each Pod's phase.

- `observedAt` is the server's snapshot time. `createdAt` is the job's creation time. When both are usable, report the age at observation as `observedAt - createdAt` with a floor of zero. With a missing or zero creation time, leave the age unknown.
- Treat `reason` as an optional scheduling observation. Keep unfamiliar reason codes verbatim. `reasonsAvailable=false` means the reason lookup is incomplete and may have returned some reasons. Even when it is true, an omitted reason leaves the cause unknown.
- An empty `jobs` array means no queued jobs matched the active account and user filter at that time. Cluster capacity needs separate evidence. Queue order and job age do not predict admission or start time.

## Common Workflows

List running or pending PyTorch/TensorFlow jobs for a user:

```bash
crater job ls \
  --user alice \
  --search experiment \
  --status Running,Pending \
  --type pytorch,tensorflow \
  --all-pages \
  --json --no-interactive
```

Inspect a job:

```bash
crater job get jpt-alice-abcde --json --no-interactive
crater job pods jpt-alice-abcde --status Running --page-size 15 --json --no-interactive
crater job events jpt-alice-abcde --json --no-interactive
```

Diagnose why one of the signed-in user's jobs is waiting. Start with the personal queue and take the exact `jobName` from its row. If the job is absent from the snapshot but its platform name is known, check its current details.

```bash
crater job queue --mine --json --no-interactive
crater job get vcjob-alice-train --json --no-interactive
crater job events vcjob-alice-train --json --no-interactive
```

Read the job's requested `resources`, `status` and `podGroupPhase` together with the returned event reasons, messages and timestamps. If placement needs more context, use `crater node ls --json --no-interactive` or `crater node get gpu-node-01 --json --no-interactive` with a relevant node name. Node readings show visible capacity and usage. Base the explanation on job and event evidence, and report what remains unknown.

View recent logs for a single-pod job:

```bash
crater job logs sg-alice-abcde --tail 200 --timestamps --no-interactive
```

View every Pod in a distributed job:

```bash
crater job logs pyt-alice-abcde --all-pods --tail 100 --no-interactive
```

Follow one selected worker:

```bash
crater job logs pyt-alice-abcde \
  --pod pyt-alice-abcde-worker-0 \
  --container worker \
  --follow
```

Create a Jupyter job:

```bash
crater job create jupyter \
  --name experiment-notebook \
  --image harbor.example/project/jupyter:latest \
  --cpu 4 \
  --memory 16 \
  --gpu 1 \
  --gpu-resource nvidia.com/gpu \
  --json --no-interactive
```

Create a distributed PyTorch job from an exact backend-compatible request:

```bash
crater job create pytorch --file pytorch-job.json --json --no-interactive
```

Stop or delete a job:

```bash
crater job delete jpt-alice-abcde --yes --json --no-interactive
```

## Notes

For exact API requests, `--file` retains the backend DTO format, including nested `tasks[]` for distributed jobs, and rejects unknown JSON fields. For exported form templates or an existing job's saved configuration, use `--from-template` or `--from-job`; the CLI migrates the template and builds the request. Do not manually rename template `data` to `tasks` or change its version to bypass migration.

Pagination and job filter validation are aggregated. If a JSON `usage_error` contains `context.issues`, fix all listed fields before retrying.

`crater job logs` automatically selects a single Pod and regular container. It never falls back to an init container: use `--container` or `--all-containers` to select init containers explicitly. For distributed jobs, explicitly choose `--pod` or `--all-pods`; for sidecar Pods, choose `--container` or `--all-containers`. `--follow` requires exactly one Pod and container and cannot be combined with `--json` or `--previous`. `--prefix` affects text output only; JSON already identifies each source with `pod` and `container` fields.
