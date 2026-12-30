[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# Contributing to Crater Backend

This guide covers `backend/`, including the `internal/storage/` service integrated in the same Go module. Read the root [CONTRIBUTING.md](../CONTRIBUTING.md) first for the repository workflow, branch rules, PR requirements, and cross-module constraints.

Use this file when you change handlers, services, DAO/model code, database migrations, storage-server code, backend configuration, or external API behavior.

## Local Environment

### Toolchain

- **Go**: `backend/go.mod` currently requires `1.25.4`. Before running backend build, test, or local-run targets, check `go version`. You can use [gvm](https://github.com/moovweb/gvm) (recommended `v1.0.22`) and run `gvm applymod` in the directory containing `go.mod`, or install Go directly.
- **kubectl**: required, recommended `v1.33`. Running the project needs a Kubernetes cluster; Kind or Minikube is fine for test/learning.
- Keep Go sources and shell scripts in LF form, as enforced by `.gitattributes`. The job-session shell scripts are embedded in the backend binary and executed in Linux containers, including when the binary is built on Windows.

When installing Go directly you may need:

```bash
export GOROOT=/usr/local/go        # change to your Go install path
export PATH=$PATH:$GOROOT/bin
go env -w GOPROXY=https://goproxy.cn,direct
```

## Local Debugging

### Runtime Config

Prefer the root unified config targets (`make config-link`, `make config-status`, `make config-unlink`, `make config-restore`) for local config. Real local-run config may require administrator-provided Kubernetes, database, network, or integration settings. Do not commit private config.

The backend is normally debugged together with the frontend while connected to existing test-cluster dependencies through config. You usually do not need to start a local PostgreSQL instance, recreate Kubernetes, or run every Crater component on your machine. For a full local frontend-backend experience, run both the main backend (`make run`) and the storage server (`make run-storage`). The storage server is required for file browsing, uploads/downloads, datasets, models, and any frontend request proxied through `/api/ss`. If your current task does not touch storage-related pages or APIs, you may skip `make run-storage` and run only the main backend plus frontend.

Backend uses:

- **`kubeconfig`**: Kubernetes client config. The backend first reads `KUBECONFIG`; if absent, it reads `kubeconfig` in the current directory.
- **`./etc/debug-config.yaml`**: application config for server ports, metrics/profiling, PostgreSQL, workspace namespaces/storage/ingress, image registry, SMTP, scheduler flags, and job-type flags. Example: [`etc/example-config.yaml`](https://github.com/raids-lab/crater-backend/blob/main/etc/example-config.yaml).
- **`.debug.env`**: git-ignored personal config created by `make run`; currently used for service port selection:

  ```env
  CRATER_BE_PORT=:8088
  ```

If a local proxy returns fake IPs, set `CRATER_AGENT_PERSONAL_LLM_DNS` on the backend process to a trusted DNS resolver's `host:port` for personal model requests. The resolved addresses still go through public IP and HTTPS checks.

### Local Run

```bash
make run
```

Once running, open Swagger UI: `http://localhost:<port>/swagger/index.html#/`.

For full local frontend-backend debugging, use three terminals:

```bash
# Terminal 1: main backend API
cd backend
make run

# Terminal 2: storage server, required for storage-related UI/API flows
cd backend
make run-storage

# Terminal 3: frontend dev server
cd frontend
make run
```

`make run` is an environment-dependent local verification step, not a required default Agent check. `make build` or tests may pass even when `make run` fails because config, Kubernetes access, database connectivity, or network access is missing. If a failure points to missing config, credentials, cluster access, or administrator-only setup, stop and tell the developer what to inspect instead of repeatedly retrying.

Common targets:

| Command | Description |
|---------|-------------|
| `make run` | Run the backend locally |
| `make lint` / `make vet` / `make imports` | Lint and formatting |
| `make migrate` | Run database migration |
| `make curd` | Generate GORM CRUD code |
| `make docs` | Generate swag docs |
| `make pre-commit-check` | Run pre-commit checks (`lint`, `docs`, and `test`) |
| `make test` | Run all offline Go unit/race tests and TensorBoard launcher tests (excluding optional Agent tests) |
| `make test-postgres` | Run PostgreSQL 16 integration tests (`CRATER_TEST_POSTGRES_DSN` required) |
| `make build` / `make build-migrate` | Build main / migration binary |
| `make run-storage` | Run the storage server locally, default port `7320` |
| `make build-storage` | Build the storage server binary without starting it |

## API And Handler Rules

- **Route by identity**: admin APIs register to the `Admin` route; user APIs register to the `Protected` route. Do not mix them.
- **Name by identity**: admin API functions take an `Admin` prefix; user API functions take a `User` prefix.
- **Document external APIs**: changing an external API must update its `swag` annotations; if no annotation change is needed, say so explicitly.
- **Decide CLI compatibility versions**: for every API consumed by the CLI, apply the root [CLI / Backend API Compatibility Versions](../CONTRIBUTING.md#cli--backend-api-compatibility-versions) rules. Update `internal/version/api.go` and the CLI constants together when the shared contract counter changes; raise `MinSupportedCLIAPIVersion` only when this backend can no longer serve the older CLI without a fallback. Never gate a request on the diagnostic version header.
- **Preserve complete-list callers without duplicating APIs**: database list routes converted to optional pagination return the legacy complete array or wrapper when neither `page` nor `page_size` is supplied. Explicit pagination uses the same permission-scoped query and returns page metadata. Resource-definition lists and Kubernetes node and Pod lists retain their existing complete-list paths and metadata handling; do not add cursor pagination to these lists as part of the database pagination change. Existing paginated endpoints retain their historical parameter aliases and response shapes. Keep compatibility tests for both database response modes; never route responses by the diagnostic version header.
- **Keep handlers thin**: handlers dispatch requests and responses. Move complex business logic to the Service layer.

## Backend Manager Lifecycle

The API and controller manager share the process signal context. Cache synchronization must succeed before API startup. An unexpected manager failure, including lost leadership, closes the API and exits promptly; a healthy follower continues serving the API while waiting for the Lease.

Scheduled patrol and cleanup callbacks use the scheduler context. Normal shutdown cancels those callbacks, stops dispatching, and waits up to ten seconds for them to finish. Patrol execution records use a separate bounded context to record cancellation and preserve an administrator's suspension. Keep the existing Lease ID and lease-expiry behavior; do not enable immediate Lease release as a shortcut around worker shutdown.

Patrol and cleanup hold PostgreSQL transaction-scoped advisory locks through callback completion and result persistence. A replacement scheduler skips a busy task even after the old scheduler stops waiting. Startup preserves patrol Running statuses; the next worker recovers them only after acquiring the task lock. Cleanup's legacy status normalization has a three-second timeout; failure is logged and startup continues to load schedules. Keep cleanup lock identities stable across upgrades. Each running guard reserves one connection in addition to the business queries, so keep capacity for both in the database pool.

The active scheduler loads CronJob configs on startup and polls the database every five seconds, with a three-second read timeout. It applies only changed IDs, types, schedules, parameters, or suspension states; Running/Idle, timestamps, and legacy EntryID do not reset timers. A follower only persists API updates; the active scheduler also applies its own writes after commit. Local application failure is logged for reconciliation or leader takeover to recover, and does not turn an already committed update into a save failure. Serialize local writes and snapshot application without holding the scheduler mutex during database I/O. Failed reads retain the previous schedules; an invalid individual config removes its local entry and is retried without blocking other tasks.

Queued callbacks acquire the task execution guard, then use a short row-lock transaction to check identity, type, schedule, and suspension and capture current parameters. A stale or paused trigger creates no execution record. Configuration writers are ordered before or after this admission point; business runs outside the row transaction with a fixed snapshot. Pausing stops later admissions and preserves the paused state during finalization; it does not cancel an admitted run. New leaders load fresh configs before scheduling. Resume, reschedule, and takeover register the next future occurrence after refresh; missed occurrences are not backfilled. For example, a daily noon task restored at 12:00:03 next runs at noon the following day. `make test-cron-config` covers reconciliation with the race detector; set `CRATER_TEST_POSTGRES_DSN` for real PostgreSQL admission and rollback tests.

These guards require a live database lock connection and cooperating backend versions. They do not fence external operations or GPU work already queued asynchronously. EMIAS, GPU analysis queues, and scheduler-extender state retain their separate multi-replica constraints. Administrator checks are documented in the [Chart configuration guide](../website/content/docs/latest/admin/chart.en.mdx#leader-election-and-backend-shutdown).

`make test` includes `make test-manager-lifecycle` for race coverage of startup failure, API/manager shutdown, callback cancellation, and bounded waiting. Run `make test-patrol-locks` with `CRATER_TEST_POSTGRES_DSN` pointing to an isolated test database to cover lock contention, shutdown timeout, finalization, suspension, and paused/crashed subprocesses with the race detector.

For a real Lease regression, run `CRATER_TEST_KUBECONFIG=/path/to/test-kubeconfig make test-leader-election` from `backend/`. This opt-in target compiles a Linux test executable, creates a dedicated `crater-election-test-*` namespace and election Role from the Chart, runs the production manager factory inside a test Pod, and removes the namespace afterwards. It checks normal lease expiry, rejoin, and renewal failure. It requires permission to create namespaces, Pods, Secrets, Roles, and RoleBindings; set `CRATER_TEST_ARCH=arm64` for ARM nodes. Providing `CRATER_TEST_POSTGRES_DSN` reachable from that Pod also checks a real Lease handoff while an old callback deliberately survives its manager.

## Image Build Submissions

Dockerfile, Pip/Apt, Envd, snapshots, and administrator builds synchronously create an Initial Kaniko record under a short transaction keyed by the complete target image link. Imported image records are scoped to their owner; built images and active builds reserve the target across users.

Kubernetes requests run after the transaction commits. The controller updates the same build record. Successful submission clears its private recovery payload immediately; confirmed failures and cancellation allow retries without waiting for a recovery scan. Cancellation intent is persisted before Job deletion so recovery cannot recreate a canceled attempt after a database failure. Terminating Jobs still block admission until foreground deletion completes. Recovery scans only unfinished submissions every 15 seconds and reuses their fixed Job name after a timeout or restart. An uncertain submission cannot be canceled until its external outcome is confirmed; a single missing Job or elapsed time does not prove rejection.

Run `make test-image-build` for offline lifecycle, tenant isolation, and migration rollback tests. Set `CRATER_TEST_POSTGRES_DSN` to an isolated PostgreSQL 16 database and run `make test-image-build-postgres` for cross-connection concurrency checks. Both targets are exercised by backend CI.

The nullable `kanikos.submission` JSONB column requires `make migrate` before running the updated backend. It is internal recovery data and is excluded from API JSON responses. During deployment, pause build submissions until all backend replicas use synchronous build records.

### Import Consistency And Historical Data

Imports, build admission (including snapshots), and build publication use the same short PostgreSQL target transaction. Import conflicts are scoped to the current owner; Initial and active builds block that owner's import. Import and publication share one check-and-create function under the target lock. Harbor and Kubernetes calls run outside this transaction.

Historical duplicate images and build/import overlaps do not block migration or backend startup. Upgrades and fresh installations do not create an active-image unique index. Existing metadata, build relationships, public flags, shared access, and soft-deleted records remain unchanged. New coordinated writes reject occupied targets without merging or deleting old rows. Soft-deleted images and revoked grants stay deleted. Reimport creates a new private record and does not inherit old grants; publication retries recognize previously deleted records and do not recreate them.

Administrators may run `GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH=/path/to/config.yaml make check-image-targets` to inspect historical conflicts. This optional command is read-only and exits nonzero for duplicate active records or build/import overlaps; its result is never a prerequisite for migration or startup. The JSON report includes metadata, effective public visibility, active grants, and build identities. Suggested survivor IDs are limited to identical pure imports. Any cleanup requires a separately reviewed data-maintenance plan; do not union sharing lists or implicitly grant access to build configuration.

The nullable recovery column still requires `make migrate`. During deployment, pause image mutations and controller publication, update every backend replica, then resume writes. Old writers and direct SQL bypass the target lock, so do not mix them with coordinated writers. Existing build Jobs may continue running while database writers are paused. No additional runtime configuration is required.

## Dataset Pagination Tests

Run `GIN_MODE=debug CRATER_DEBUG_CONFIG_PATH="$PWD/etc/example-config.yaml" go test ./internal/service/dataset -count=1` for SQLite coverage. To execute the same list regressions against PostgreSQL 16, set `CRATER_TEST_POSTGRES_DSN` to a dedicated test database and run `make test-dataset-postgres`. The test role needs permission to create schemas. Each test creates and removes its own schema. CI runs both database modes in separate steps.

## Job Template Compatibility

Clone-job flows depend on the job template captured with the job at creation time. The current template payload is the frontend import/export JSON (`version`, `type`, `data`) produced from `frontend/src/components/form/types.ts` metadata and stored by the backend as an opaque template string.

When changing job creation configuration fields, request/response schema, or template serialization:

- Treat the job template payload as a versioned schema. If the change should block old templates or exported configs from being imported/cloned, bump the corresponding frontend `MetadataForm*` version so the block is explicit and intentional.
- If old templates should remain usable, add a frontend migration from the previous version to the new version in `frontend/src/components/form/types.ts`; later old versions must migrate by chaining adjacent-version migrations through the shared import helpers in `frontend/src/utils/form.ts`.
- Keep template creation, clone/replay, and public API behavior aligned; update `swag` annotations and frontend job creation / clone handling when the payload changes.
- Verify current-version clone/import succeeds, supported obsolete versions are migrated, and unsupported older versions are clearly blocked.

## Errors And Security

Backend errors are part of the user-facing API contract. They must give the frontend and CLI enough structured facts to tell users what failed and enough stable facts for administrators to troubleshoot.

- Treat the implementation definitions as the live reference for the error contract: `backend/internal/bizerr/groups.go` defines business error groups and codes; `backend/internal/resputil/handle.go` maps those groups to HTTP status codes; `backend/internal/resputil/response.go` defines the `code` / `data` / `msg` response envelope. The generated frontend constants come from `frontend/src/services/generator.py` and `frontend/src/services/error_code.ts`. Do not copy long error-code tables into documentation; mention concrete codes only as examples.
- Use RESTful HTTP status codes that match the failure semantics in `resputil.HandleError`. Do not collapse all failures into `500` or the legacy `Error()` helper. Examples: invalid caller input belongs in the `400xx` group, state or dependency conflicts belong in `409xx`, and platform or dependency failures belong in `5xx`. These are examples; check the definition files above before choosing or adding a code.
- For new code, return `bizerr` errors and send them with `resputil.HandleError`; keep `backend/internal/resputil/code.go` only for legacy compatibility. Pick an existing `bizerr` group before adding a new one.
- Define new business error codes in `backend/internal/bizerr/groups.go` only when the frontend, CLI, or an external caller needs a stable machine-readable reason. The group must stay aligned with the HTTP status selected by `resputil.HandleError`.
- Error messages returned to clients must be clear, accurate English. Prefer actionable messages that name the invalid field, missing resource, conflicting state, required permission, or unavailable dependency. Do not return generic messages such as `failed`, `invalid`, or raw Go errors when the caller can act on a more specific explanation.
- Keep user-facing messages safe: do not include secrets, tokens, internal IPs, kubeconfigs, SQL fragments, stack traces, or private infrastructure details. Wrap lower-level errors with `bizerr.*.Wrap` so server logs keep the cause while the API response stays safe.
- When adding or changing an API error path, verify how the frontend and CLI will present it. The response envelope remains `code`, `data`, and `msg`; clients may show `msg` directly and expose `http_status` / business `code` for support. If a page needs special behavior, document which business code it handles and why.
- Never concatenate SQL strings in `backend/internal/storage/` or the DAO layer; use parameterized queries.
- Never hardcode secrets, tokens, passwords, internal IPs, kubeconfigs, or production credentials.

## Database Changes

Use GORM + gormigrate + GORM Gen for schema changes.

1. Update model structs in `dao/model/*.go`.
2. Add a migration item in `cmd/gorm-gen/models/migrate.go`.
3. Use migration IDs in `YYYYMMDDHHmm` format.
4. Implement both `Migrate` and `Rollback`.
5. Run `make migrate`.
6. Run `make curd` to regenerate CRUD helpers.
7. Commit the model, migration, generated code, and business code together.

Pulling code that updates `migrate.go` means you should run `make migrate`. A brand-new database is initialized automatically by `make migrate`; Helm deployments run migration automatically through an InitContainer.

Detailed workflow: [`cmd/gorm-gen/README.md`](./cmd/gorm-gen/README.md).

## Storage Server

The storage service is built from `cmd/storage-server/main.go` inside the backend Go module. Use `make run-storage` to start it locally. Use `make build-storage` only when you need to verify or package the storage server binary.

```bash
make run-storage
make build-storage
```

Runtime environment variables:

- `CRATER_STORAGE_PORT` (preferred, fallback `PORT`, default `7320`)
- `CRATER_STORAGE_ROOT` (preferred, fallback `ROOTDIR`, default `/crater`)

For local debug, put these in `backend/.debug.env` and run `make run-storage`. If `make run-storage` fails because required config, filesystem permissions, Kubernetes access, or administrator-provided settings are unavailable, stop and ask the developer to inspect the environment instead of repeatedly retrying.

## Debugging With VSCode

The repo root `.vscode/launch.json` provides a "Backend Debug Server" configuration. Open the project at the root, set breakpoints, press `F5`, and select it. Its `cwd` is `${workspaceFolder}/backend`, `program` points to `backend/cmd/crater/main.go`, and it connects to the cluster via `KUBECONFIG`.

## Job Phase Query Tests

`make test` includes the isolated SQLite phase and queue assertions (`CRATER_PHASE_TEST_DATABASE=sqlite`). They cover the shared display-phase fixtures, legacy status queries, intersecting status/phase filters, facet scopes, stable ordering and pagination.

For the real PostgreSQL dialect, provide `CRATER_TEST_POSTGRES_DSN` through the environment, pointing to a dedicated PostgreSQL 16 test database, then run the following targets.

```bash
make test-job-phases-postgres
make test-job-phases-postgres-performance
```

The first target executes the same query assertions on PostgreSQL and checks Overview owner/GPU facets. Each database fixture uses temporary tables on a pinned transaction, and cleanup rolls back the transaction and closes the connection. The Backend PR Check supplies an ephemeral PostgreSQL 16 service and waits for its health check before running this target. Connection details and credentials for developer environments belong outside Git.

The performance target creates 10,000, 100,000 and 1,000,000 synthetic jobs in temporary tables, with JIT disabled for reproducible comparisons. It records `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)` for the existing creation-time and raw-status sorts, display-phase sorts, and scoped/unscoped phase facets. Each `PHASE_PLAN` log entry contains the dataset size, query case and complete plan for comparing execution time and index use. Run it separately from the functional CI checks when measuring performance.

## Before Submitting Backend Changes

- Run `make test` for unified offline tests, or `make pre-commit-check` for final lint, docs, and test checks; set `CRATER_TEST_POSTGRES_DSN` and run `make test-postgres` when testing PostgreSQL 16 changes.
- `make test` covers the offline Go packages (including SQLite dataset pagination, job phases, SSH/exec access, container selection, user environment, streaming, and browser query-token/native Header parsing with `-race`) plus the TensorBoard launcher Python suite, without requiring a database or cluster.
- Backend Agent/LLM test files must declare `//go:build agent` on line 1 so they stay excluded from default `make test`, `make pre-commit-check`, and backend PR CI regardless of test function naming; run them explicitly with `-tags=agent` (such as `make test-agent-tools`, `make test-agent-job-submission`, `make test-llm-config-audit`, or `make test-agent-audit-postgres`).
- If API behavior changed, confirm `swag` annotations, frontend usage, CLI behavior, and error presentation are aligned.
- If an API used by the CLI changed, record whether `APIVersion` and `MinSupportedCLIAPIVersion` changed and why.
- If job template payloads changed, confirm the versioning / compatibility decision.
- If database schema changed, include migration and generated code.
- Record exact checks and any developer manual verification for the PR description.
