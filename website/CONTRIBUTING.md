[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# Contributing to Crater Documentation

This guide covers product documentation in `website/` and developer documentation in repository Markdown files such as `docs/` and module-level `.md` files. Read the root [CONTRIBUTING.md](../CONTRIBUTING.md) first for repository workflow, PR requirements, and manual documentation review rules.

Use this file when you add, move, or edit user-facing docs, deployment docs, troubleshooting docs, contributor docs, or generated documentation references.

## Choose The Right Documentation Home

Start every documentation change by deciding who the reader is.

- **`website/`** is for platform users: cluster users and cluster administrators. Administrators are still platform users here. Put deployment, usage, administration, troubleshooting, and operational guidance here. Avoid code-level implementation details unless they are needed to explain observable behavior.
- **`docs/` and module-level Markdown** are for developers and contributors who work with the code. Put architecture notes, development workflows, implementation reasoning, maintenance instructions, and contributor-facing design notes here.
- **README files** stay user-facing and concise. Do not turn README files into internal development manuals.

If a document is in the wrong place, move it rather than duplicating competing explanations.

## Versioned Documentation

Product documentation under `website/content/docs/` is organized by Crater version and configured in [`website/docs-versions.json`](docs-versions.json):

- **Manifest (`website/docs-versions.json`)**: Lists `defaultVersion` (initially `v1.4.5`) and `versions` (initially `v1.4.5`, `v1.4.4`, and `latest`). Formal release entries record the software tag (`id`, `ref`), release `commit`, `chartVersion`, and `appVersion`, plus the initial documentation source (`docsRef`, `docsCommit`); `latest` tracks `main`.
- **Development vs. release snapshots**: `website/content/docs/latest/` holds the continuously maintained documentation for `main` (marked as development in the UI). Each `website/content/docs/vX.Y.Z/` directory documents software release `vX.Y.Z`. Its initial content can come from the release tag or a reviewed later documentation commit. Corrections and clarifications in published snapshots are allowed, provided they preserve the software behavior of that release; subsequent revisions are tracked in Git history.
- **Automatic maintenance**: The translation workflow processes `latest` and shared UI files. Review corrections to release snapshots explicitly, including their translations.
- **Locale and root metadata conventions**: Keep the four-language file suffix convention in every version directory (no suffix for Chinese, `.en` for English, `.jp` for Japanese, `.ko` for Korean). Each version's root `meta*.json` files must keep `"root": "version"`.
- **Section navigation**: Use Fumadocs `DocsLayout`, with `root: "version"` for versions and `root: true` for user/admin sections. Keep `index` in each section’s `pages` so the framework identifies section overview routes. A compact section switch in the sidebar banner links to the current language and version; the native tree shows only the selected section’s chapters. Only version roots enter the native dropdown. The version overview omits a duplicate sidebar tree. Snapshot generation applies these metadata conventions and preserves existing icons. Navigation styling lives in `src/components/docs/sidebar.css`.
- **Assets**: Keep doc-embedded screenshots and diagrams inside the version directory (`content/docs/<version>/...`) so they travel with the snapshot. Shared files under `website/public/` (outside `public/docs-assets/`) are copied to `website/public/docs-assets/<tag>/` when a release snapshot is created.

### Adding a Release Snapshot

1. Fetch the release tag locally and verify it matches `version` and `appVersion` in that tag's `charts/crater/Chart.yaml`:

   ```bash
   git fetch origin tag vX.Y.Z
   ```

2. Run the snapshot command in `website/`:

   ```bash
   cd website
   pnpm docs:snapshot vX.Y.Z
   ```

   By default, the script extracts docs and `website/public/` assets from the tag commit. If documentation was completed after the software release, use `pnpm docs:snapshot vX.Y.Z --docs-ref <reviewed-commit>` instead. Review that commit's `content/docs/latest/` for applicability to the release before selecting it. Both docs and assets come from the selected documentation commit; Chart metadata always comes from the software tag. The script records both source commits, sets `"root": "version"` on the snapshot's root `meta*.json`, updates `content/docs/meta.json` and `docs-versions.json`, and refuses to overwrite an existing version.
3. Creating a snapshot does not switch the site's default version. When a new release should become the default, update `defaultVersion` explicitly in [`website/docs-versions.json`](docs-versions.json).
4. To supplement an existing release's docs, edit `content/docs/vX.Y.Z/` and its versioned assets directly, review the relevant translations, and rebuild the site. Keep the software tag and initial source metadata unchanged; Git history records these later edits. Apply corrections relevant to ongoing development to `latest` as well.

### Public and Embedded Entry Points

The public site uses `defaultVersion`. Frontend image builds pass `CRATER_DOCS_EMBEDDED=true`, `CRATER_DOCS_APP_VERSION`, and `CRATER_DOCS_BUILD_TYPE` from the same version step used by the application:

| Build | Initial document version |
| --- | --- |
| Public website | Manifest `defaultVersion` |
| Embedded `release`, matching `vX.Y.Z` snapshot | That software version |
| Embedded `development` | `latest` from the build checkout |
| Embedded `release`, snapshot not yet available | `latest` from the release build checkout, with an explicit missing-snapshot notice |

Navigation, homepage links, search defaults, and unversioned redirects use this selection. The stable badge still follows the manifest. An already published image keeps its bundled documentation; publishing a later snapshot updates the online site, and a subsequent image build can include it. `docsBuildContext()` is shared by Next configuration, notices, machine indexes, and the redirect script. Embedded builds fail if their application version/build type is missing.

Source links to this repository's `main` branch are resolved against the document's software ref in HTML and Markdown. Explicit references to other versions and repositories are retained. Version-menu and legacy-URL fallbacks use `missing-page=<requested-path>` and display that path as text; static redirects preserve the original query and fragment.

### Machine-Readable Public Documentation

Fumadocs `includeProcessedMarkdown` and `getText('processed')` supply the same source content used by the website. A static build exports:

- `/crater/llms.txt`: platform introduction, version policy, and links to all locale/version indexes.
- `/crater/llms/<language>/<version>/index.json`: document metadata and Markdown/HTML links.
- `/crater/llms/<language>/<version>/<document-id>.md`: plain Markdown with metadata, title, code, tables, callouts, image descriptions/URLs, and resolved Chart components. The version overview uses `index.md`; section overviews use names such as `user.md`.

Frontmatter can declare `audience` (`user` or `admin`), `category`, `keywords`, and `related` links. The build derives stable document IDs from slugs, version, requested/source language, translation fallback, source path, initial snapshot commits, Chart version, and `contentRevision` (SHA-256 of the rendered body). A content revision identifies exported text, while `docsCommit` identifies the initial snapshot; later corrections are tracked in Git.

Consumers select the deployed software version first, then language, and inspect `translationFallback` when a translation is missing. Development content is labeled `latest`. Documentation describes concepts and procedures; the active form protocol supplies current fields, choices, and constraints; authorized read-only tools supply live resources, quotas, and policies. Keep these responsibilities aligned when changing a feature. Agent consumers can adopt these endpoints independently of the website build.

Only `content/docs/` product documentation is exported. User and administrator audiences are both public. Internal documentation requires its own authenticated publication boundary and must stay outside this public collection and its assets.

### Coverage Checklist

Use this inventory when changing a feature. Paths in the guide column are relative to `content/docs/latest/`; code paths are relative to the repository root. “Follow-up” identifies a remaining writing task, not a percentage of feature coverage. Update the affected source guide, translations, links, examples, and this checklist together.

| Area | Current guide | Code/contract to consult | Remaining maintenance |
| --- | --- | --- | --- |
| Interactive and batch jobs | `user/quick-start/interactive`, `batchprocess`, `job-configuration` | `frontend/src/utils/form.ts`; `backend/internal/handler/vcjob/` | Keep defaults, units, mounts and startup behavior synchronized |
| PyTorch DDP / TensorFlow PS | `user/quick-start/pytorch-ddp`, `tensorflow-ps` | Job forms; `vcjob/pytorch.go`, `tensorflow.go`; deployed Volcano plugins | Verify plugin environment behavior when upgrading Volcano |
| Templates | `user/quick-start/jobtemplate` | `frontend/src/components/form/types.ts`; `frontend/src/utils/form.ts` | Document new format migrations and reproduction requirements |
| CLI tasks | `user/toolbox/cli` | `cli/docs/COMMANDS.md` | Maintain task entry points; keep full option contracts in COMMANDS |
| Images: Dockerfile, Envd, Pip/Apt, snapshots | `user/image/`, `admin/image/` | `frontend/src/routes/portal/env/images/`; image build handlers | Follow-up: consolidate duplicated introductions and refresh build-failure examples |
| Workspace, account storage, sharing, upload | `user/file/file`, `sharefile`; `admin/deployment/storage` | Storage handlers; `cli/docs/COMMANDS.md` file commands | Follow-up: add a concise role/permission matrix for shared paths |
| Models, datasets, downloads and quotas | `user/file/model`, `dataset`, `download-quota`; `admin/more/model-download-quota` | Download and quota handlers | Keep readiness, pause/resume, deletion and storage semantics aligned |
| Accounts, resource quota and billing | `user/quick-start/user-account`; CLI account commands | `frontend/src/routes/admin/accounts/`; `backend/internal/handler/account.go`, `quota.go`, `resource.go` | Follow-up: add end-to-end quota and billing examples |
| Job locks, approval and cleanup policies | `admin/index`; CLI order/admin-job contracts | `backend/internal/handler/operations/`; `frontend/src/routes/admin/cronjobs/` | Follow-up: a dedicated guide for saved policies, previews/history and lock durations |
| Monitoring and diagnosis | `user/toolbox/logger`; `user/problems/`; `admin/deployment/prometheus` | Portal/admin monitor pages; job events/logs | Follow-up: expand symptom-to-event troubleshooting examples |
| TensorBoard | `user/toolbox/tensorboard-panels`; `admin/more/tensorboard-panels` | TensorBoard handlers, launcher and Chart values | Existing lifecycle/authentication guidance; check against each change |
| Scheduling | `admin/more/scheduler-extender`; `admin/deployment/volcano` | Scheduler extender, queue admission and quota logic | Follow-up: translate the scheduler-extender guide (currently Chinese fallback) |
| Agent, registration and user fields | `user/crater-agent`; `admin/more/crater-agent`, `user-approval`, `user-fields` | Agent/approval/identity configuration and forms | Synchronize docs when capabilities merge; do not document pending features as released |
| Installation and Chart configuration | `admin/quick-start`, `deploy-on-cluster`, `chart` | `charts/crater/values.yaml`; generated `charts/crater/README.md` | Maintain common workflows here and the full generated values reference with helm-docs |

### Assets and Build Size

The snapshot script copies tracked public assets from the selected documentation commit, excluding `public/docs-assets/` to avoid recursively copying older snapshots. Current assets are localized hero screenshots, branding, and license notices. Keep product screenshots with their document when possible; keep generated Pagefind/build output out of Git. PR-only screenshots belong in PR attachments, outside the product tree.

Record build duration, `out/` bytes/file count, document/Markdown page count, and `public/docs-assets/` size when adding versions. The frontend image bundles the entire export, so static bytes are relevant to image growth; they are not browser first-load transfer measurements. Keep complete snapshots until measured growth warrants a retention policy.

The standalone legacy `website/.gitlab-ci.yml` uses public `node:22.17.0` and installs pnpm explicitly. GitHub Actions remains the repository's documented build/release route; verify the GitLab project's configured CI path and deployment ownership before enabling that standalone pipeline.

## Running The Website Locally

For `website/` changes:

- NVM and pnpm v10+ are expected.
- The Makefile automatically installs and selects the Node.js version declared in `.nvmrc` before running pnpm.

```bash
cd website
make install
make run
```

Common commands:

| Command | Purpose |
|---------|---------|
| `make install` | Install dependencies with the configured Node.js version |
| `make run` | Start the local docs site |
| `make build` / `pnpm build` | Build all listed versions into `out/` and generate search index and legacy redirects |
| `pnpm search:local` | Build the local Pagefind search index under `public/pagefind` |
| `pnpm docs:snapshot vX.Y.Z [--docs-ref <reviewed-commit>]` | Create release docs from the tag or a reviewed documentation commit |
| `pnpm test:docs` | Test snapshot provenance, overwrite protection, and legacy redirects |
| `pnpm test:docs:export` | Check generated Markdown, indexes, links, assets and version metadata after a build |
| `pnpm lint` | Run ESLint on `website/` |
| `pnpm tsc` | Run TypeScript type checking on `website/` |
| `make pre-commit-check` | Run docs checks (WebP images and Chart version placeholders) before submitting |

All versions listed in `docs-versions.json` are built together in a single `pnpm build`, with public entry points using `defaultVersion` as the latest formal release and `latest` marked as development. At the end of the build, static redirect pages are generated for legacy unversioned doc URLs (preserving query strings and hashes) and marked so Pagefind does not index the redirect stubs.

## Writing Rules

- Keep docs accurate to the target version's code and chart behavior.
- Write for the target reader. Platform users need operational steps and observable behavior; contributors need source paths, architecture, and maintenance context.
- Integrate changes into the surrounding document structure. Do not append isolated patch notes just because a new rule or detail is needed; reorganize nearby paragraphs, lists, or headings so the final document reads as one coherent guide with a clear flow.
- Prefer relative document paths for internal links within docs so navigation stays within the active version and language. Switching languages preserves the current version, and search is scoped to the active language and version.
- Keep page screenshots and images inside the version's doc directory so snapshots remain self-contained.
- Prefer clear procedures over broad descriptions. Include prerequisites, expected results, and rollback/troubleshooting notes when useful.
- Avoid leaking secrets, internal-only endpoints, private cluster names, or credentials.
- Documentation changes must be read and checked manually by the developer before commit or push, as required by the root CONTRIBUTING.

## Terminology

Use Crater terms consistently:

- **Account** / **账户** refers to the scheduling queue/accounting concept in Crater. Do not use it as a generic login account term.
- When a term has established product meaning, keep it consistent across website docs, UI text, and contributor docs.

## Chart Version Placeholders

For `website/` Helm deployment/install/upgrade commands involving `oci://ghcr.io/raids-lab/crater`, never hardcode chart versions.

- Put `<CraterChartVersionNotice />` near deployment commands that require a chart version. For formal release versions (`vX.Y.Z`), the notice, badge, and `<chart-version>` substitution read `chartVersion` from the snapshot metadata in `website/docs-versions.json`; for `latest`, they read from the current `charts/crater/Chart.yaml`. In both cases, the `Chart.yaml` source link points to the corresponding version (`ref` tag or `main`). Keep the text concise and synchronize all translations.
- Use `<chart-version>` inside bash/yaml examples.
- Do not write literal examples such as `--version 1.2.3`.
- Chart configuration detail pages should use `<ChartBadge />`.

`docs/` and contributor docs do not have the same website component injection. Prefer placeholders such as `<chart-version>` when mentioning deployment commands there.

## Before Submitting Documentation Changes

- Confirm the document is in the right place and right version directory (`content/docs/latest/` vs. a release snapshot) for its reader.
- Run `make pre-commit-check`, `pnpm lint`, and `pnpm tsc` in `website/` when touching the docs site.
- Check links, examples, terminology, and chart version placeholders.
- Ask the developer to manually read the changed docs and judge whether key context, steps, and operational details are complete.
- If frontend/UI docs changed, include screenshots in the PR when relevant to the user-visible behavior.
