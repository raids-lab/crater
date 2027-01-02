---
title: Crater CLI Guide
description: Install and sign in to Crater CLI, understand API compatibility, JSON and exit code contracts, external agent Skills, CPU/GPU jobs, and exec/SSH access.
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - crater skills
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI (`@raids-lab/crater-cli`) lets you sign in, switch scheduling accounts, submit and inspect jobs, transfer remote files, and connect to running containers from your terminal. See [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) for the authoritative command contract and full flag list.

## Installation and Platform Packages

`@raids-lab/crater-cli` installs the native binary for your OS and CPU architecture via optional dependencies (`@raids-lab/crater-cli-{linux,darwin,win32}-{x64,arm64}`) while exposing the `crater` command. Do not pass `--no-optional` or `--omit=optional`; Windows support is experimental.

```bash
# Install the npm latest dist-tag (currently 1.4.5)
npm install -g @raids-lab/crater-cli

# Pin the package version matching a specific released cluster, for example:
npm install -g @raids-lab/crater-cli@1.4.5
```

When targeting unreleased `main` backend features (such as `crater user fields` or `crater job queue`), build the development binary from source in `cli/`.

## Product Version, API Version, and Compatibility Diagnostics

`crater` separates **product version** from **API contract version**:

* **Product version**: Reported by `crater --version` or `crater version --json` (SemVer such as `1.4.5` for releases; `dev` for source development builds).
* **API version**: Integer contract identifier between the CLI and backend, independent of `/api/v1` URL paths. On `main`:
  * **CLI**: API version `14`, minimum supported backend API `14`.
  * **Backend**: API version `14`, minimum supported CLI API `14`.

When LDAP matches an existing account by employee number, the Crater username may differ from the login name. CLI v13 saves the login name. CLI v14 saves the username returned by the backend. When CLI v13 connects to a v14 backend, `crater compatibility` reports that the CLI is too old.

Regular commands send `User-Agent` and `X-Crater-API-Version` headers for diagnostics only and do **not** run automatic handshakes or block requests globally. Run `crater compatibility` explicitly when checking version alignment (no login required; pass `--platform <URL>` when no active identity exists):

```bash
crater version --json
crater auth login --platform https://crater.example.com --mode ldap
crater compatibility
crater compatibility --platform https://crater.example.com --json
```

* Exits `0` when compatible; exits `4` (`api_error` / `ERR_API_VERSION_MISMATCH`) when either side is below the other's minimum or when an older backend returns HTTP 404 on `/api/cli/compatibility`; exits `2` (`usage_error`) when no active identity exists and `--platform` is omitted.
* Commands whose endpoints do not depend on the mismatched contract can still run; commands requiring newer or changed contracts (such as API 14 `crater auth login --mode browser` or API 13 approval sorting) may fail or behave inconsistently.

## Identities, Account Context, and Automation Contract

### CLI login on a headless server

For single sign-on, replace the URL below with your cluster’s HTTPS address. You can authorize the CLI from a different device even if the server has no browser.

```bash
crater auth login --platform https://crater.example.edu --mode browser
```

Scan the QR code or open the link printed in the terminal. Sign in, check the account and terminal code, and approve within five minutes. Scanning alone grants no access. Approve only requests you initiated.

### Authentication and Account Switching

* **Login identities (`auth`)**: Stored in `state.json` (`0600`) keyed by `(platform_url, username, method)` where `method` is `ldap` (default), `normal` or `browser`. `crater auth ls --json` omits `token` and `refresh_token`, and the CLI automatically refreshes expired access tokens when a `refresh_token` is present. Never share passwords, tokens, or `state.json`, and avoid plain `--password` in interactive shell history.
* **Account context (`account`)**: Determines scheduling queue and billing ownership. `crater account use NAME` requires the exact `name` returned by `crater account ls` rather than a nickname or numeric ID, and updates the stored credentials for the active identity:

```bash
crater account ls
crater account current --json
crater account use NAME
```

### JSON Output, Streams, and Exit Codes

* **`--json`**: Forces `--no-interactive` and can appear anywhere before `--`. Success payloads (`{"status":"OK","data":{...}}`) go to `stdout`; structured errors (`{"category":"...","code":"...","message":"...","context":{...}}`) go to `stderr`.
* **Exit codes**: `0` success; `1` unstructured error; `2` `usage_error` (invalid/missing flags or local `ERR_NOT_FOUND` missing credentials); `3` `cancelled` (structured user cancellation); `4` `api_error` (HTTP 4xx/5xx, network errors, `compatibility` mismatch, or `job exec` non-zero remote exit `ERR_REMOTE_COMMAND_FAILED` with `context.exit_code`); `5` `system_error` (local config/file I/O, JSON encoding, `job exec` output exceeding 16 MiB, or OpenSSH non-zero exit).

## External Agents and CLI Skills

When connecting an external AI agent (such as Claude Code or Codex) to Crater, install the bundled [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills):

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/cli -l
npx skills add https://github.com/raids-lab/crater/tree/main/cli -g --all
```

Key agent conventions defined in `cli/skills/`:

* Read `crater-cli-shared` first, pass `--json --no-interactive` for programmatic reads, parse `data.*` from `stdout`, and inspect `category`, `code`, and `context` from `stderr`.
* Paginated list commands default to page `1` with `15` items; check `data.pagination.total` before requesting further pages and reserve `--all-pages` for cases that need the full list.
* `crater-cli-auth` separates platform/user switching (`auth switch`) from scheduling account switching (`account use`). Confirm user intent before mutating commands and never add `--yes` silently.
* `crater-cli-job` uses `crater job queue --mine --json`, `crater job get JOB --json`, and `crater job events JOB --json` for scheduling diagnostics. Administrator commands live under `crater admin ...` rather than an `--admin` flag.

## Common Tasks and Job Submission

| Task | Commands | Notes |
| --- | --- | --- |
| Inspect queues and jobs | `crater job queue --mine`, `crater job get JOB`, `crater job pods JOB`, `crater job events JOB`, `crater job logs JOB` | `JOB` is the platform job name from `crater job ls` |
| Submit custom or interactive jobs | `crater job create custom`, `crater job create jupyter\|webide` | Accepts CLI flags or `--file <json>` |
| Submit distributed jobs | `crater job create pytorch --file <json>`, `crater job create tensorflow --file <json>` | `--file` consumes backend request JSON, not Web UI template envelopes |
| Manage remote files | `crater file ls [remote-path]`, `crater file mkdir <remote-path>`, `crater file upload <local-file> <remote-path>`, `crater file download <remote-file> [local-path]` | Logical roots are `user`, `public`, and `account`; `upload` does not create parent directories |
| Download models and datasets | `crater download create`, `crater download model <NAME>`, `crater download dataset <NAME>`, `crater download ls`, `crater download logs <ID>` | Runs server-side on the platform |
| Images, resources, and orders | `crater image ls --available`, `crater resource ls --with-vendor-domain`, `crater order ls`, `crater template ls` | `crater user fields` reads enabled profile fields |

### CPU and GPU Custom Job Examples

Upload a script and submit a single-node job (replace `IMAGE` with an accessible image; see [Job Configuration Reference](../quick-start/job-configuration.md) for CLI vs. Web defaults). Ensure the remote parent directory exists before `crater file upload`:

```bash
crater file ls user
crater file mkdir user/project
crater file upload ./train.py user/project/train.py

# CPU job example
crater job create custom \
  --name cpu-training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

For GPU or accelerator jobs, query the cluster's resource names and node availability first, then replace `GPU_RESOURCE_NAME` with the `name` listed by `crater resource ls` (`--gpu-resource` defaults to `nvidia.com/gpu`):

```bash
crater resource ls --with-vendor-domain
crater node ls --gpu nvidia --gpu-available

crater job create custom \
  --name gpu-training \
  --image IMAGE \
  --cpu 4 \
  --memory 16Gi \
  --gpu 1 \
  --gpu-resource GPU_RESOURCE_NAME \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

Track status and logs using the platform job name:

```bash
crater job ls
crater job logs JOB
```

## Connecting to Running Jobs (`exec` and `ssh`)

`JOB` below is the platform job name. `job exec` tunnels over platform WebSockets without requiring specific CPU architectures, accelerator vendors, local `kubectl`, or container `sshd` (user exec requires API v7; admin `crater admin job exec JOB` requires API v10):

```bash
# Open interactive login shell (allocates TTY automatically)
crater job exec JOB

# Run non-interactive commands and piped scripts (put command after --)
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB --json --no-interactive -- python -V
crater job exec JOB --env-mode container -- env
```

* `--env-mode` defaults to `user` (probes the user's login shell environment up to 10s / 1 MiB); switch to `--env-mode container` if shell startup blocks.
* `job exec` selects `NB_USER` or the container's current user and starts a separate process inside WebIDE/Jupyter containers; invoke Conda environments explicitly (`conda run -n myenv python ...`).
* For local SSH, configure container `sshd` and public keys per the [SSH Guide](./ssh/ssh-func.md), then run `crater job ssh JOB` or `crater job ssh JOB --connect [--identity-file FILE] [--user USER]`. SSH preserves admin access, whereas `job exec` requires owning the job in the active account (admins use `crater admin job exec JOB`).
