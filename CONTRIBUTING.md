[English](CONTRIBUTING.md) | [简体中文](docs/zh-CN/CONTRIBUTING.md)

# Contributing to Crater

This document is the starting point for contributing to the Crater monorepo. It explains the repository-wide workflow first, then points you to the module-specific rules you need for the files you are changing.

If you are new to Crater, read this file in order once. During day-to-day work, use it as a checklist and jump into the relevant module `CONTRIBUTING` before editing code.

> [!IMPORTANT]
> **AI-assisted development requires the Crater developer Skills.** Before using an AI tool to contribute, install the repository's `crater-devel-*` Skills and ensure the agent loads `crater-devel-shared` and the relevant task Skills. See [Agent Skills](#agent-skills) for installation instructions. Skills guide the workflow; they do not replace this document or the contributor's responsibility to review and verify the changes.

## How The Docs Fit Together

- **README** files are for users. They explain what Crater is, how to use it, and how to deploy it.
- **CONTRIBUTING** files are for contributors. This root file defines the repository-wide workflow; module files define module-specific engineering rules.
- **`.github/instructions/*`** files are Copilot review checklists. They reference `CONTRIBUTING` and may repeat important MUST/SHOULD checks, but they are not independent rule sources.
- **`skills/`** contains Agent workflows. Skills route AI agents through tasks and may repeat important rules, but development constraints that affect code, docs, APIs, UI, charts, or tests must live in `CONTRIBUTING` first.
- **`cli/docs/*`** contains the CLI command contract and implementation narrative. Start from `cli/CONTRIBUTING.md`.

## Choose The Right Module Guide

Before changing files, open the guide for the area you are touching:

| Change area | Required guide |
|-------------|----------------|
| `backend/` including `internal/storage/` | [backend/CONTRIBUTING.md](backend/CONTRIBUTING.md) |
| `frontend/` | [frontend/CONTRIBUTING.md](frontend/CONTRIBUTING.md) |
| `website/`, `docs/` | [website/CONTRIBUTING.md](website/CONTRIBUTING.md) |
| `cli/` | [cli/CONTRIBUTING.md](cli/CONTRIBUTING.md), then the relevant `cli/docs/*` file |
| `charts/` | [charts/CONTRIBUTING.md](charts/CONTRIBUTING.md) |

If a change crosses modules, follow every relevant module guide and the cross-module rules near the end of this file.

## First-Time Setup

Command blocks below fall into two categories:

- **Run in order**: execute sequentially during first-time setup, usually once (e.g. clone, configure remotes, install hooks).
- **Example commands**: illustrate everyday Git operations; replace placeholders (such as `YOUR_USERNAME`, `feature/your-feature-name`) and adapt to your context. **Do not copy and run an example block as-is.**

### Fork

Creating new development branches on the main repository (`raids-lab/crater`) and pushing directly to `main` are not allowed. You must fork the repository, develop on your fork, and open a Pull Request to merge into the main repository.

In your browser, open the main repository at [https://github.com/raids-lab/crater](https://github.com/raids-lab/crater), sign in to GitHub, and click **Fork** in the top-right corner to create a fork under your account.

### Clone and configure remotes

The main repository is `https://github.com/raids-lab/crater`. Task branches and PR branches must be pushed to your fork, not to the main repository. Do not push directly to `main` on the main repository, and do not create branches there.

**Recommended: clone the main repository and add `myfork` for your fork**

**Run in order** (first-time remote setup):

```bash
git clone https://github.com/raids-lab/crater.git
cd crater
git remote add myfork https://github.com/YOUR_USERNAME/crater.git
git remote -v
```

Convention: `origin` = main repository (`raids-lab/crater`), `myfork` = your fork (replace `YOUR_USERNAME` with your GitHub username).

**Example commands** (how to sync `main` and push task branches; adapt branch and remote names):

```bash
git checkout main
git fetch origin
git rebase origin/main
git push myfork main
```

```bash
git push myfork feature/your-feature-name
```

**Alternative: clone your fork, then add the main repository as `origin`**

If you cloned your fork first (so the default `origin` points to your fork), rename it and add the main repository.

**Run in order** (first-time remote setup):

```bash
git clone https://github.com/YOUR_USERNAME/crater.git
cd crater
git remote rename origin myfork
git remote add origin https://github.com/raids-lab/crater.git
git remote -v
```

Then pull from `origin` and push to `myfork` using the **example commands** under the recommended setup.

**Alternative: use only your fork as the remote**

If you prefer a single remote, clone your fork and keep the default `origin` pointing to it.

**Run in order** (clone the repository, usually once):

```bash
git clone https://github.com/YOUR_USERNAME/crater.git
cd crater
```

After **Sync fork** on GitHub, **example commands** (update local `main`):

```bash
git checkout main
git pull origin main
```

**Example commands** (push a task branch):

```bash
git push origin feature/your-feature-name
```

### Install Git hooks

Installs the repository pre-commit hook so `git commit` automatically delegates to `make pre-commit-check` in the affected sub-projects before the commit is created. The hook is primarily maintained for macOS and Linux POSIX shell environments; it may fail on Windows, so Windows contributors should run the relevant module checks manually or use WSL.

**Run in order** (once after cloning):

```bash
make install-hooks
```

## Local Debugging

### Topology

Crater is deployed as multiple Kubernetes-backed components, but local development usually does **not** mean recreating the whole cluster or starting every dependency locally. Frontend and backend are rarely useful in isolation; for local debugging, start at least both of them together. Start `backend`'s storage server only when the task touches storage-server behavior or storage paths.

Runtime configuration should point local services at the existing test-cluster services that the project already uses, such as Kubernetes, PostgreSQL, storage, registry, networking, or integrations. Do not start a separate local database or mock a full cluster unless the task explicitly requires isolated infrastructure work. Environment-specific values must come from a developer or administrator and stay out of Git.

### Configuration

Some backend/frontend runtime config is environment-specific and may require administrator-provided Kubernetes config, database, network, or integration credentials. Do not invent private config and never commit it.

You can keep local config in one directory and link it into the modules:

```text
config/
├── backend/
│   ├── .debug.env
│   ├── kubeconfig
│   └── debug-config.yaml
└── frontend/
    └── .env.development
```

Useful targets:

- `make config-link CONFIG_DIR=~/develop/crater/config`: create symlinks, backing up existing files as `.bak`
- `make config-status`: show config file status
- `make config-unlink`: remove symlinks only
- `make config-restore`: restore files from `.bak`

Module-specific setup details live in each module guide.

## Start A Change

Everyday Git operations use the same two categories: **run in order** and **example commands** (do not copy example blocks as-is).

### Understand the requirement before editing

Before writing code, verify the root cause and rule out deployment or environment configuration mistakes (such as overlapping Ingress hostnames or missing Secret/ConfigMap mounts); never patch application code to mask a misconfigured deployment. Prefer the simplest declarative change or existing mechanism (such as a standard `helm upgrade` or existing Volcano Job template) over new controllers, runtime migration jobs, dynamic RBAC hooks, or state machines, and do not copy one-off legacy workarounds across modules. For complex, architectural, or cross-module work, reach consensus on the design in an issue before implementation.

### Sync local `main` from the correct source

Do this before creating a task branch. Repeat the same freshness check before the final commit and before any push: if local `main` has fallen behind the main repository, update `main` first, then rebase the task branch onto the latest local `main`. Keep task branches linear; do not merge `main` into a task branch unless a maintainer explicitly asks for it.

With the dual-remote setup (`origin` + `myfork`), **example commands** (update local `main` from the main repository):

```bash
git checkout main
git fetch origin
git rebase origin/main
```

If you use only your fork as the remote, run **Sync fork** on GitHub first, then **example commands**:

```bash
git checkout main
git pull origin main
```

### Branch prefixes and commit types

Before creating a task branch, choose the **type** for your change from the table below and use the matching prefix in the branch name (such as `feature/` or `fix/`). The prefix identifies the change type, not its author or development tool: do not use personal, account, or AI-tool prefixes such as `zhangsan/` or `codex/`, or prepend them to a type prefix. This applies equally to human-created and Agent-created branches. Commit subjects use the same types.

| type | Branch prefix | Meaning |
|------|---------------|---------|
| `feat` | `feature/` | New feature |
| `fix` | `fix/` | Bug fix |
| `docs` | `docs/` | Documentation change |
| `style` | `style/` | Code style / formatting |
| `refactor` | `refactor/` | Refactoring |
| `test` | `test/` | Tests |
| `chore` | `chore/` | Build / tooling |

Commit subjects use the format `type: subject` or `type(scope): subject`, where `scope` is optional and can name the changed area, such as `docs(cli): add command examples`. This format applies only to the first line of the commit message; the full commit message may include a body and trailers such as `Signed-off-by`.

### Create a task branch locally

If you are on `main` or on a branch that does not match the task, pick a prefix from the table above and create or switch to a clear task branch. Unless a maintainer requests otherwise, use the form `<prefix><short-description>` with lowercase English and hyphens in the description (for example, `feature/add-job-submission-form`).

**Example commands**:

```bash
git checkout -b feature/your-feature-name
```

For an existing branch, rebase it onto the latest local `main` to keep history linear. Prefer rebase over merging `main` into a feature branch.

### Implement according to the module guide

Use the existing architecture, helper APIs, and style. Keep changes focused on the task.

## Core Engineering Rules

These rules apply in every module:

- **Build for real user needs**. Features should solve concrete user problems, not just add implementation surface. Keep user experience in mind when designing behavior, error messages, workflows, defaults, and documentation.
- **Use `make` for build, lint, and tests** when a Makefile target exists. Prefer module targets over direct `go`, `pnpm`, or `helm` commands.
- **Check Go before Go builds/tests**. For Go sub-projects such as `backend/` and `cli/`, run `go version` and make sure it matches the sub-project `go.mod` / module guide before running build, test, or local-run targets.
- **Write code comments in English**, consistent with existing naming style and architecture.
- **Use the project copyright owner in new license headers**. Starting from June 2026, new or updated file-level copyright headers and NOTICE files should use `The Crater Project Team, RAIDS-Lab` regardless of where the contributor comes from. Use the correct year for the file header: for example, a file first published in 2026 should use `Copyright 2026 The Crater Project Team, RAIDS-Lab`, while project-level notices may use a project year range such as `2023-2026`.
- **Never commit secrets**: no keys, tokens, passwords, internal IPs, kubeconfigs, certificates, or production credentials.
- **Ask when unsure**. If a rule or context is missing, clarify instead of guessing.
- **Keep the `main` / tag publish split**. Publish workflows must follow [Publish Workflows](#publish-workflows): `main` updates one set of artifacts, exact `vX.Y.Z` tags another. Do not use GitHub Release events as triggers.
- **Suggest rule changes openly**. If an existing rule would hurt quality, architecture, or security in a specific case, point it out and propose updating the relevant document instead of silently violating it.

## Verify Before Commit Or Push

### Run the relevant automated checks

The root pre-commit check works on staged files. **Example commands** (replace `<your-files>` with actual paths):

```bash
git add <your-files>
make pre-commit-check
```

You can also run full checks inside a sub-project (enter the relevant directory as needed; **not** a single block to run end-to-end):

```bash
cd frontend && make pre-commit-check
cd backend && make pre-commit-check
cd website && make pre-commit-check
cd cli && make pre-commit-check
```

### Require developer manual verification

Automated or AI-run checks do not replace developer judgment. Unit tests, mock servers, synthetic stubs, and substitute base images do not establish runtime or deployment readiness; runtime, Chart, and integration changes must be verified against the test cluster using the platform's default images, without silently skipping OS or environment checks in scripts. Before submitting a PR for formal review (opening a non-draft PR or marking a Draft PR Ready for review), the developer must personally inspect the affected behavior, pages, commands, generated artifacts, or docs and decide whether the change is acceptable. If you want to run CI before completing manual verification, you may push the task branch to your fork and open a Draft PR retaining the automated pre-check baseline markers, then complete manual verification and replace those markers before marking the PR Ready for review.

Agents may help by listing pages to open, roles to use, operations to perform, commands to try, or documents to read. Agents may keep a temporary task note with the checks they ran and the manual checks requested, then reuse those notes when preparing the PR description.

Documentation changes require manual reading by the developer before formal review submission. Do not submit AI-generated docs for review that have not been read and judged by a developer; generated docs often miss important context, steps, or operational details. The developer should revise the docs directly or ask the Agent to adjust them before marking the PR Ready for review.

Before the final commit and before any push, confirm again that the task branch is based on the latest intended base. If `main` changed while the task was in progress, update local `main`, rebase the task branch, rerun the relevant checks, and re-review any conflict resolution.

## Commit And Push

If the PR has only one commit, we recommend making the commit message consistent with the branch name: replace `/` with `:` and `-` with spaces. For example, branch `docs/contributing-command-hints` becomes `docs:contributing command hints`; branch `feature/portal-add-job-form` becomes `feature:portal add job form`.

If the PR has multiple commits, write each commit subject in `type(scope): subject` format according to the table above.

New commit subjects must use one of these forms:

```text
type: subject
type(scope): subject
```

Allowed types are `feat`, `fix`, `docs`, `style`, `refactor`, `test`, and `chore`. Scope is optional, but useful for naming the changed area, such as `docs(cli): add command examples`.

The subject format applies only to the first line. If the commit needs more context, add a blank line after the subject and write a body. DCO sign-offs are commit trailers and should appear after the body, for example:

```text
docs: add project notice

Explain how Crater publishes license and notice files.

Signed-off-by: Your Name <you@example.com>
```

### Developer Certificate of Origin

By submitting a contribution to Crater, you agree that your contribution is licensed under the Apache License, Version 2.0, unless you explicitly state otherwise. You also represent that you have the right to submit the contribution.

DCO sign-off is recommended for all contributors and required for contributors who are not members of The Crater Project Team. By signing off a commit, you certify that you have the right to submit the contribution and agree that it is licensed under the Apache License, Version 2.0.

Use `git commit -s` to add a sign-off when committing:

```bash
git commit -s -m "feat(portal): add job submission form"
```

If you forgot the sign-off on your latest commit, add it with:

```bash
git commit --amend -s
```

Crater does not currently reject pull requests with an automated DCO workflow. Maintainers may still ask external contributors to add or confirm their sign-off before merging.

When squash-merging a PR, maintainers must preserve existing `Signed-off-by` lines in the final squash commit message, without duplicating them. Maintainers must not add a contributor's `Signed-off-by` line unless the same sign-off already appears in the contributor's commits or the contributor has explicitly confirmed it in the pull request. If a maintainer makes substantive changes while merging, the maintainer should add their own sign-off.

Automation and Agent workflows that create commits on behalf of a developer should use `git commit -s` by default, but must not add a sign-off silently. Before creating the commit, the Agent must explain that `Signed-off-by` is a DCO statement that the developer has the right to submit the contribution under the project license, then show the complete commit message, including every `Signed-off-by` line, for developer review. The proposed subject must also follow the commit subject format above.

After `make install-hooks`, `git commit` triggers the installed pre-commit hook. The hook checks staged files, enters the affected sub-projects, and runs their `make pre-commit-check` targets before allowing the commit. This automatic commit-time check is mainly designed for macOS and Linux; it may not work correctly on Windows. On Windows, run the affected modules' `make pre-commit-check` targets manually, or use WSL.

Specify files or directories explicitly and avoid `git add .`. **Example commands**:

```bash
git add backend/internal/handler/user.go
git commit -s -m "feat(portal): add job submission form"
git push myfork feature/your-feature-name
```

Push task branches only to your fork remote (`myfork` with the dual-remote setup; `origin` if your fork is the only remote).

## Open And Iterate On A Pull Request

AI assistance is welcome, but the developer remains responsible for understanding and controlling the change. Before a PR is created or updated, the developer must review the branch name, changed-file list, final diff, verification results, and PR description. If an Agent created the commit, it should show the actual branch name and committed file list before preparing or creating the PR.

The PR description must be **bilingual Markdown** and cover:

- **Intent**: one-sentence summary and motivation if any.
- **Core changes**: grouped by what changed, not merely by file.
- **Test verification**: only checks actually performed, clearly separating automation/AI checks from developer manual checks.
- **Screenshots**: frontend / UI changes should provide actual interface screenshots in the PR description or a PR comment; explain when there is no meaningful visible change or a screenshot cannot be captured. For other changes, actual-execution screenshots are recommended when they materially help review, for example CLI output. Verification screenshots must come from an actual browser or real execution: an Agent may operate the real environment and capture them, but AI-generated or simulated images are not acceptable evidence, and Agent-captured results belong under AI checks rather than developer manual checks. Missing or incomplete screenshots warrant a brief reminder in the review overview, not a code finding, inline comment, or a merge-blocking recommendation solely on that basis. Screenshots used only by the PR should be uploaded as PR attachments instead of committed to the repository; unrelated committed files remain a separate change-scope issue.
- **Configuration compatibility**: every development PR must state whether it supports the current formal version’s configuration files, identify the Chart baseline, and give the basis for that conclusion. If choosing incompatibility, explain the design goal, tradeoffs, and why retaining compatibility was not chosen, then summarize upgrade requirements and the maintenance-team decision. Follow the [image compatibility rules](#image-compatibility-with-released-charts). For changes with no runtime or configuration impact, state that compatibility is unaffected and why.
- **Other notes**: other special risks, migration notes, or rollout notes when applicable.
- **Related issues**: GitHub-recognizable references such as `Resolve #208`, one per line when applicable.

Keep the description short when the change is simple. Agent-specific PR description workflow lives in `skills/crater-devel-shared/SKILL.md`; the template and examples live in `skills/crater-devel-shared/references/pr-description-template.md`. When an Agent drafts or submits a PR description without concrete, verbatim real-environment verification details supplied by the developer in the session (for example, opening a Draft PR to run CI first, or after blanket confirmations without specific actions and observed outputs), the PR must be created as a Draft PR and retain the verbatim automated pre-check attestation (`Verification baseline aligned with repository automated pre-check guidelines.` / `验证基线已对齐仓库自动化预检指引。` and `<!-- crater-trace: agent-assisted-pending-manual-proof -->`) instead of fabricated manual test claims, until concrete verification results replace those markers for formal review. Non-draft PRs submitted for review while still retaining unverified baseline markers, relying solely on synthetic mocks for runtime changes, or introducing unvetted overengineering are returned for rework before detailed code review.

After pushing a branch, an Agent may create the PR directly when tooling such as `gh` is available, or output the PR description in a code block for the developer to use. In either case, the Agent must show the PR description to the developer and get confirmation before using it to create or update a PR.

Before opening or updating a PR, run the relevant local review path for the changed area when one exists, such as `skills/crater-devel-review/SKILL.md` for repository-wide Agent review or `cli/docs/REVIEW.md` for CLI changes. Treat review as an iteration step: answer valid findings with fixes and document any accepted residual risk instead of treating the first diff as final.

After creating the PR, check workflow status. The PR may need multiple rounds of iteration with Copilot review or human review. An Agent may fetch the PR link itself or ask the developer for it, inspect review comments, judge whether each suggestion is correct and worth changing, then propose a modification plan. Do not apply review-driven code changes until the developer has discussed and approved the plan.

## Publish Workflows

Publishing follows two tracks: development images from `main` and versioned artifacts from release tags. Published tags identify fixed source commits.

- **`main` updates** (with each workflow's path filters): frontend, backend, and storage push development images to GHCR. Chart changes accumulate until release preparation.
- **Exact `vX.Y.Z` tags**: image workflows publish version-tagged artifacts, and Helm publishes the chart to GHCR OCI. Both `version` and `appVersion` in `charts/crater/Chart.yaml` must equal the tag version. CLI stages npm packages through trusted publishing; a maintainer approves them on npm before they become public.
- **GitHub Release** provides optional release notes. The push events above trigger artifact publishing; images and charts are distributed through GHCR and CLI packages through npm.

### Release Preparation And Verification

- The maintenance team coordinates shared release version bumps. Developers must discuss and agree on the release version with the team before changing Chart `version` / `appVersion`.
- The maintenance team chooses the three-part release version (`major.minor.patch`) from all changes since the previous formal release, following [charts/CONTRIBUTING.md](charts/CONTRIBUTING.md). Complete the release content and verification, then include the reviewed What's New text and translations, Chart `version` / `appVersion`, and Chart README update in the final release-preparation commit.
- Merge that commit into `main`, confirm the merged SHA, and immediately create and push the matching `vX.Y.Z` tag on that commit. For squash merges, use the resulting main commit SHA.
- Before pushing the tag, check the target version, What's New version, Chart fields, CI results, and developer manual checks. Application build versions and API compatibility counters follow their own rules below.
- Follow the publishing workflows and verify the image and Chart artifacts. Complete the CLI's [npm approval and installation checks](cli/CONTRIBUTING.md#staged-npm-publication). Cluster administrators deploy the published artifacts through their environment's deployment process.
- Retry a failed workflow on its original tag and commit. Release source fixes under a new version and tag.

### Release Notes

Use the target commit's reviewed [What's New](frontend/CONTRIBUTING.md#whats-new) as the basis for GitHub Release notes. Adapt the introduction and highlights for cluster administrators, covering relevant deployment, configuration, compatibility, operations, and upgrade changes alongside user-visible improvements. Include the upgrade or migration steps needed for that release.

Before drafting, read the most recent one or two formal GitHub Releases and follow their title, language order, section structure, and changelog-link format. Use the actual release version, adapt in-app wording for this audience, and link the full changelog from the previous release to the target tag. Follow the maintainer's preferences when adjusting the format or language.

## Application Build Versions

Frontend, backend, storage, and CLI build workflows use `hack/set-build-version.sh` to derive one consistent set of build fields.

- A release tag such as `v1.1.1` produces `AppVersion=1.1.1` and `BuildType=release`.
- Release tags must use exactly `vX.Y.Z`; prerelease tags such as `v1.1.1-rc.1` are not supported. Crater does not currently need prerelease channels, and their additional release, version-comparison, and artifact-cleanup complexity is not justified.
- The version portion of GitHub release tags must follow SemVer, so tags with leading-zero numeric identifiers such as `v01.2.3` are not accepted; this is a repository tag-naming constraint, not an application-code constraint.
- A development commit produces `AppVersion=<base>+dev.<first-parent-distance>.g<short-sha>` and `BuildType=development`, for example `1.1.1+dev.8.g0163298b`.
- The base is the nearest reachable release tag on the first-parent history. Git chooses an unambiguous abbreviated commit name.
- `CommitSHA` remains the full commit SHA, and `BuildTime` remains the UTC build timestamp.
- Development build metadata identifies an artifact but does not determine release precedence or API compatibility. CLI/backend compatibility uses the separate API version contract below.

Which commits start which publish workflows, and which artifacts those workflows produce, is defined in [Publish Workflows](#publish-workflows).

## CLI / Backend API Compatibility Versions

This contract applies only to APIs consumed by the independently distributed CLI. The administrator-deployed frontend is outside its scope.

The compatibility check helps users diagnose command failures. When it passes, users should be able to rule out an API version mismatch in routine troubleshooting and focus on the actual error, such as invalid input, insufficient permissions, a network issue, or the state of the platform. Set the supported version range so this conclusion holds for the CLI's documented operations under normal conditions.

- Backend constants live in `backend/internal/version/api.go`; CLI constants live in `cli/internal/version/version.go`.
- `APIVersion` is one shared, monotonically increasing API-contract counter. Backend and CLI must carry the same current value after an API contract consumed by the CLI changes.
- Behavior and semantics count even when paths and request/response shapes stay the same: new error or job types, or changes to user-visible processing that could leave an older CLI missing important information or misinterpreting results, require a shared `APIVersion` increment. Small bug fixes that correct faulty logic or restore intended behavior, and internal changes without meaningful CLI-visible impact, normally do not. Judge the actual user impact rather than treating every backend edit as an API change.
- Version `1` is the first published contract. Value `0` must not be published as a supported contract. If a handshake explicitly reports `0`, the CLI treats it as a pre-contract legacy version so it can explain which minimum-version check fails; a missing version field or a negative value remains invalid or unknown.
- Each side independently owns the minimum peer it needs: the backend owns `MinSupportedCLIAPIVersion`; the CLI owns `MinSupportedBackendAPIVersion`. They need not be equal and must not be raised merely because `APIVersion` changes.
- Judge each minimum by the actual behavior of the affected commands and options with an older peer. If a known contract difference causes a documented operation to fail or produce an incorrect result and there is no equivalent fallback, raise that side's minimum to the first peer API version that provides the required contract. A fallback preserves compatibility when it completes the same operation with its documented behavior.
- Every PR changing an API used by the CLI must state the version decision in its description or verification notes, including “unchanged” with a reason.

The table illustrates how to apply this principle. Base each decision on the actual behavior of the affected operations.

| Example change | `APIVersion` | Minimum peer version |
|--------|--------------|----------------------|
| Backend implementation only, small bug fixes restoring intended behavior, frontend-only API, or CLI-local behavior | Unchanged | Unchanged |
| Add a CLI command that can only run through a new backend endpoint | Increment on backend and CLI | Raise the CLI's minimum backend version to the version that adds the endpoint. Keep the backend's minimum CLI version if older CLI commands still work as documented |
| Add a field or behavior that the CLI can handle with the same documented result on an older peer | Increment on backend and CLI if the CLI-consumed contract changes | Unchanged for the side that preserves the documented result |
| Change/remove a CLI-consumed path, method, required field, field type, meaning, authorization requirement, or response structure | Increment on backend and CLI | Raise the minimum on each side where the change prevents the documented operation from completing correctly with the older peer |
| CLI begins requiring a capability already present in the backend API contract | Unchanged | If there is no fallback, raise the CLI's minimum backend version to the API version that first provided the capability |

The CLI sends `User-Agent: crater-cli/<product-version>` and `X-Crater-API-Version: <APIVersion>`. These headers are untrusted diagnostic metadata: the backend must not use them for authorization, compatibility decisions, response-shape switching, or mandatory rejection. The backend may derive display-only job client metadata from the User-Agent: the CLI prefix identifies CLI jobs, and browser User-Agent strings are treated as a best-effort Web signal. This provenance is spoofable and must not be treated as an audit identity. Only the explicit `crater compatibility` diagnostic calls public `GET /api/cli/compatibility`; ordinary business commands do not perform a handshake and must not be gated by compatibility results.

## Cross-Module Rules

- **Front/back identity consistency**: Admin views call admin APIs only (URL / function name carries the `admin` prefix); regular users call user APIs. Both sides must correspond.
- **Sync docs on feature launch**: New features or significant changes must update `website/` docs accordingly.
- **Sync chart on config-structure change**: When a change touches configuration structure, update `charts/` and synchronize `charts/crater/README.md`. Development PRs keep the shared Chart version unchanged and accumulate configuration changes for the maintenance team’s formal release. Keep `version` and `appVersion` identical; increase them together during formal release preparation following `charts/CONTRIBUTING.md`.

### Image Compatibility With Released Charts

Images are updated more frequently than Helm Charts. By default, new images must start and preserve existing functionality with the current published formal Chart, its supported values (including user overrides), and the configuration and deployment manifests it renders. For example, when the current formal Chart is `1.4.5`, use that released Chart as the compatibility baseline.

- Prefer sensible application defaults or opt-in behavior for new configuration. Existing functionality should continue to work when new fields are absent; a default added only to the development Chart does not reach deployments using the released Chart.
- Verify affected startup paths and existing functionality with the released Chart configuration, including representative supported overrides. Also check the new feature's behavior when new configuration is absent. Record the baseline version, checks performed, and results.
- Every development PR states whether the new images support the current formal version’s configuration files, the Chart baseline, and the evidence for the conclusion. For changes with no runtime or configuration impact, a brief explanation that compatibility is unaffected is sufficient.
- Exceptions are allowed when explicit configuration is required or the team chooses a different compatibility boundary. Explain the design goal, alternatives and tradeoffs, and why the team chooses not to retain compatibility. For example, explicit administrator configuration may be preferable to an implicit default. Discuss and agree on that decision with the maintenance team. Supplement the design rationale with affected versions and functionality, required values changes / Chart upgrades / migration steps, and the team’s decision. Include upgrade guidance in the relevant administrator docs and release notes.
- Development PRs keep the shared Chart `version` / `appVersion` unchanged. Merge values, template, and other configuration updates together with their documentation as development changes; the platform accumulates them without publishing a new Helm package for each change. The maintenance team coordinates the version bump and tag publication during formal release preparation. Development images continue to follow their existing publishing workflow.

## Maintaining Development Conventions

When adding or changing development conventions, keep the source of truth clear:

- Put development constraints and expected engineering outcomes in the appropriate `CONTRIBUTING` document: root for repository-wide rules, module-level files for module-specific rules, and `cli/docs/*` for CLI behavior contracts.
- Use `.github/instructions/*` as review checklists that reference `CONTRIBUTING`; they may repeat important MUST/SHOULD checks, but must not become independent rule sources.
- Use `skills/` for Agent task routing, AI development workflow, and operational guidance. Skills should reference the relevant `CONTRIBUTING` documents, and may repeat important conventions as high-priority reminders.
- If a rule primarily controls the AI development process, it may live in the relevant Skill; if it affects resulting code, docs, APIs, UI, charts, or tests, record it in `CONTRIBUTING` first.

## Agent Skills

The repository ships developer Agent Skills under `skills/` that guide AI agents through Crater development tasks. See [skills/README.md](skills/README.md) for their scope, boundaries, and per-skill responsibilities.

List available skills from GitHub:

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/skills -l
```

Install all Crater developer skills globally for supported agents:

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/skills -g --all
```
