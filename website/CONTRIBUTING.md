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

### Coverage Checklist and Source Audit Record

Use this inventory when changing a feature or reviewing documentation accuracy. Document paths are relative to `content/docs/<version>/`, and code paths are relative to the repository root. Source static inspection and executed runtime/cluster checks are recorded separately; update the affected guide, its four-language variants (`zh`, `.en`, `.jp`, `.ko`), links, examples, and the matching row below together.

- **Current audit baseline**: `latest` content checked against `0fb8a247` (synced with `main` commit `16ad6457`); release snapshots checked against actual `v1.4.4` (`ce2950c7`) and `v1.4.5` (`a9b8b6a6`) tag sources (`git show <tag>:...`).
- **Site-wide build and export checks (unified requirement for all rows below)**: Run `pnpm lint`, `pnpm test:docs`, `pnpm tsc`, `pnpm build`, and `pnpm test:docs:export` in `website/` after final edits (not repeated per row below; each row's Remaining Follow-ups lists only guide-specific business/cluster checks). Current status: `pnpm lint`, all 11 `pnpm test:docs` script tests, `pnpm tsc`, `pnpm build`, and both `pnpm test:docs:export` checks pass (`700` HTML and corresponding Markdown document pages, `12` locale/version indexes, `253` legacy-URL redirects).

#### Audited Document Families

| Document / Versions & Locales | Issues Found | Source Basis | Corrections | Verification | Remaining Follow-ups |
| --- | --- | --- | --- | --- | --- |
| `user/quick-start/job-configuration.md` (`latest`; `zh`, `en`, `jp`, `ko`) | Merged submission rejection into `Pending`; misstated backend relative-path resolution for `tensorboardLogDir` and shell-only env expansion; implied the image architecture filter pins runtime architecture; overstated placement/queue-quota scope; omitted Web Custom `Shell` mapping, WebIDE `/home/<user>/workspace` mount, and quota preconditions | `frontend/src/routes/portal/jobs/new/{webide,jupyter,single,pytorch-ddp,tensorflow-ps}-job.tsx`; `frontend/src/components/form/image-form-field.tsx`; `frontend/src/utils/tensorboard.ts`; `backend/pkg/utils/tensorboard.go`; `backend/internal/handler/vcjob/{vcjob,lifecycle,util,custom}.go`; `backend/pkg/vcjob/admission/admission.go`; `backend/internal/service/queue_quota_service.go`; `backend/internal/util/quota.go`; `charts/crater/templates/job/custom-start-configmap.yaml` | Separated pre-creation rejection from queued `Pending` and linked `./job-lifecycle.md`; clarified image architecture filter vs. full `image.archs` submission (use node control to pin multi-arch images), current-node/constraint placement checks, and admin-enabled/queue-configured quota checks; documented Pod `$(VAR_NAME)` forward ordering vs. `NB_USER`/`NB_GID`/`NB_UID` append; fixed `TENSORBOARD_LOGDIR` handling; added `Shell` dropdown and default mount/`workingDir` tables plus storage quota preconditions | Source static check against `0fb8a247` (review follow-up on `7941e8e8`); confirmed all 4 locales and `./job-lifecycle.md` target on disk | None |
| `user/quick-start/interactive.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Used outdated `20260922` JSON with lab-specific username/Harbor image; missed `20261103` fields (`sysAdminEnabled`, `tensorboardLogDir`, `subPath: "user"`); omitted Jupyter vs. WebIDE mount and quota preconditions | `frontend/src/components/form/types.ts` (`MetadataFormJupyter` `20261103`); `frontend/src/utils/form.ts`; `jupyter-job.tsx`; `webide-job.tsx`; `backend/internal/util/quota.go` (`HEAD`, `v1.4.4`, `v1.4.5`) | Upgraded 12 examples to `20261103` (`alertEnabled: false` in `latest`; `true` in `v1.4.4`/`v1.4.5`), replaced private values with placeholders and field guidance, added WebIDE persistence and quota preconditions, and kept `job-configuration.md` links out of release snapshots | Source check across 3 versions. Functional: all 12 JSON templates passed each version's real `importFromJsonString`, migration, and `jupyter-job.tsx` `formSchema` checks (invalid `type`/mounts rejected; `latest` `sysAdminEnabled` reset and absolute log path checks passed) | None |
| `user/quick-start/batchprocess.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Misstated default Custom mount as `/mnt/`; used `cd /mnt/mnist;\npython train.py` and outer-quote advice; used `../data` in MNIST script; kept `sleep 600;//...` syntax error in `v1.4.4`/`v1.4.5` | `frontend/src/routes/portal/jobs/new/single-job.tsx`; `backend/internal/handler/vcjob/custom.go`; `backend/internal/util/quota.go` (`HEAD`, `v1.4.4`, `v1.4.5`) | Documented default `user` -> `/home/<user>` mount, `workingDir`, and `/crater-start.sh` before custom `/mnt/mnist`; changed startup to `cd /mnt/mnist && python train.py` without outer quotes; unified MNIST path to `./data` (`/mnt/mnist/data`) with download/offline and GPU prerequisites; fixed `sleep 600 # ...` | Source check across 3 versions. Functional: 4-language Python AST parity passed; real `sh` test confirmed training launches in existing mount and `cd` failure aborts before launch | Execute full GPU/PyTorch MNIST training on cluster |
| `user/quick-start/jobtemplate.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Contained Chinese typos (`通过通过`, `更行`); lacked `20261103` migration/`subPath: "user"`/`tensorboardLogDir`/`sysAdminEnabled` notes in `latest` and import/export/reproducibility guidance in `v1.4.4`/`v1.4.5` | `frontend/src/components/form/types.ts`; `frontend/src/utils/form.ts` (`HEAD`, `v1.4.4`, `v1.4.5`) | Fixed typos; added `20261103` migration and post-import verification in `latest`; added matching 4-language import/export and reproducibility sections to `v1.4.4` and `v1.4.5` without linking `job-configuration.md` | Source check across 3 versions; import/migration behavior cross-checked via the 12 `interactive*.md` template schema runs | None |
| `user/quick-start/pytorch-ddp.md` (`latest`; `zh`, `en`, `jp`, `ko`) | Linked upstream Volcano `pytorch.go` `v1.13.0` instead of deployed `1.10.0`; omitted unset `workingDir`/`command` and `RunAsUser: 0` behavior; `jp`/`ko` missed persistence guidance | `backend/deployments/volcano/{README.md,values.yaml}` (`1.10.0`); `pytorch-ddp-job.tsx`; `backend/internal/handler/vcjob/{pytorch.go,util.go}`; `v1.10.0` vs. `v1.13.0` `pytorch.go` comparison | Aligned upstream link to `v1.10.0` (noting identical `MASTER_ADDR`/`MASTER_PORT`/`WORLD_SIZE`/`RANK` injection); documented unset defaults and root command execution; aligned persistence notes across 4 languages | Source check against `0fb8a247`. Functional: DDP shell launch template tested with capture entrypoint confirmed `WORLD_SIZE`, `RANK`, `MASTER_ADDR`, and `MASTER_PORT` expand into expected `torch.distributed.run` args | Execute multi-node GPU PyTorch DDP training on cluster |
| `user/quick-start/tensorflow-ps.md` (`latest`; `zh`, `en`, `jp`, `ko`) | Omitted unset `workingDir`/`command`, `[sh, -c, command]` `RunAsUser: 0` execution, empty `tensorflow.go` `env`/`svc` plugin args, and `worker-0` chief TensorBoard convention | `backend/internal/handler/vcjob/{tensorflow.go,util.go}`; `tensorflow-ps-job.tsx`; `frontend/src/i18n/locales/zhCN/translation.json` | Documented `env`/`svc` job plugins (empty plugin args; platform does not generate `TF_CONFIG`), `workingDir`/`command` execution rules, and `worker-0` chief TensorBoard logging across 4 languages | Source check against `0fb8a247`. Functional: 4-language Python AST parity passed; temporary-fixture `bootstrap.py` run with stub `train.py` verified `ps-0`/`worker-0`/`worker-1` `TF_CONFIG` generation and entrypoint env | Execute full GPU/distributed TensorFlow PS training on cluster |
| `user/toolbox/tensorboard-panels.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Claimed all 5 job types default to `/home/<user>/tensorboard-runs/<job>` (WebIDE uses `/home/<user>/workspace/tensorboard-runs/<job>`); omitted `TENSORBOARD_LOGDIR` env mapping, placeholder-only backend expansion, and CLI/API `envs` rule | `webide-job.tsx`; `jupyter-job.tsx`; `single-job.tsx`; `pytorch-ddp-job.tsx`; `tensorflow-ps-job.tsx`; `frontend/src/utils/tensorboard.ts`; `backend/pkg/utils/tensorboard.go`; `vcjob.go` (`HEAD`, `v1.4.4`, `v1.4.5`) | Separated WebIDE default directory from the other 4 job types; clarified `TENSORBOARD_LOGDIR` injection, `__CRATER_JOB_NAME__` replacement, event-file/mount persistence, and `worker-0` chief summary behavior across 3 versions and 4 languages | Source check across `HEAD`, `v1.4.4`, and `v1.4.5` | None |
| `admin/chart.mdx` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Contained 5 fabricated monitoring keys (`prometheus.*`, `grafana.*`, `monitoring.timezone`); misdescribed `grafanaProxy` as deploying Grafana; wrong LDAP `uid`/`gid` defaults in `v1.4.4`/`v1.4.5`; wrong `tls` Base64 note; omitted `cronjobConfig` having no template; misstated `readOnlyMany`, `postgres.TimeZone`, `tensorboard.affinity`, and `storage.pvcName` as anchored to `backendConfig.storage.pvc.readWriteMany` | `charts/crater/{values.yaml,README.md}`; `charts/crater/templates/{_helpers.tpl,grafana-proxy/*,ingress/*,crater-agent/*,crater-backend/*,cronjob/*,storage-server/{rwxpvc,deployment}.yaml}`; `backend/pkg/config/config.go`; `backend/internal/util/volumes.go` (`HEAD`, `v1.4.4`, `v1.4.5`) | Removed fabricated keys; rewrote as scenario guides pointing to `charts/crater/README.md` (`helm-docs`) while keeping `<ChartBadge />` and `backendConfig.port`; fixed `grafanaProxy`, plaintext PEM `tls`, `cronjobConfig`, `readOnlyMany` (nullable string, RO PVC only when already RO), `storage.pvcName` vs. `backendConfig.storage.pvc.readWriteMany` (used by backend to configure job PVC mounts) as independent fields with a `storage.create: false` existing-PVC YAML example in `namespaces.job` (`ReadWriteMany`), `tensorboard.affinity` (`DoesNotExist` `nvidia.com/gpu.present`), separate `postgres.TimeZone` vs. `dbBackup.timeZone`, and strict `latest`/`v1.4.5`/`v1.4.4` key boundaries | Source and template check across `HEAD`, `v1.4.4`, and `v1.4.5` (review follow-up on `7941e8e8`). Targeted 3-version `helm template` rendering for the existing-PVC reuse example (`storage.create: false`, `storage.pvcName: crater-shared`, `backendConfig.storage.pvc.readWriteMany: crater-shared`) passed across `latest`, `v1.4.4`, and `v1.4.5`: no shared PVC created in `namespaces.job` (`crater-workspace`), `webdav-deployment` references `crater-shared`, `backend-config` ConfigMap sets `readWriteMany=crater-shared`, and all 12 `chart*.mdx` YAML snippets match the verified config; static link, version-leak, and Chart-placeholder checks passed in prior round | Verify remaining Chart scenarios beyond the existing-PVC reuse example on a target cluster |
| `admin/deployment/volcano.mdx` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Assumed static `lab-a`/`lab-b` + `ResourceQuota` queues; mixed `svc` Job plugin into scheduler plugins and listed disabled `numa-aware`; claimed `gang` starts Pods simultaneously; misattributed `LLaMA-Factory` to ACT Lab; omitted repo-root `-f` path and `1.10.0` vs. `v1.13.4` distinction | `backend/deployments/volcano/{README.md,values.yaml}`; `backend/pkg/vcqueue/queue.go`; `backend/internal/handler/account.go`; `backend/internal/handler/vcjob/*.go`; `backend/go.mod` (`HEAD`, `v1.4.4`, `v1.4.5`) | Documented Volcano `1.10.0` (Go API `v1.13.4`), dynamic Account/User queues (`default`, `q-a<id>`, `q-a<id>-u<id>`, account leaf queues), actual scheduler actions/plugins without `numa-aware`, `svc`/`pytorch` as `vcjob.spec.plugins`, `minAvailable` gang semantics, third-party `LLaMA-Factory`, `-f backend/deployments/volcano/values.yaml` from repo root, and version-valid links | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link and leak checks passed | Verify deployment and scheduling on a live Kubernetes/Volcano cluster |
| `user/toolbox/cli.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files; added `jp`/`ko` in `v1.4.4`/`v1.4.5`) | Lacked product vs. API compatibility (`latest` 13/12/13; `v1.4.5` 11/11/8; `v1.4.4` 8/8/8; npm `latest` = `1.4.5`), `crater compatibility` diagnostic scope, `--json` stdout/stderr & exit codes (`0/1/2/3/4/5`), GPU `--gpu`/`--gpu-resource` examples, `file mkdir`, and `cli/skills/`; missing `jp`/`ko` in `v1.4.4`/`v1.4.5` | `cli/internal/version/version.go`; `backend/internal/version/api.go`; `cli/docs/{COMMANDS.md,SPEC.md}`; `cli/cmd/{compatibility,job,resource,file_mutation}.go`; `cli/npm/*`; `cli/skills/*/SKILL.md` (`HEAD`, `v1.4.4`, `v1.4.5`) | Added version-pinned install, API compatibility, `compatibility` diagnostics, auth/account context, JSON/exit-code contract, Skills, `file mkdir`, and CPU/GPU job examples across 4 languages; added `cli.jp.md`/`cli.ko.md` to `v1.4.4`/`v1.4.5`; isolated `v1.4.4` (no `admin job exec`) and `v1.4.5` (no `job queue`/`user fields`) | Source check across 3 versions. Functional: 7 CLI contract parent tests (`go test ./cmd` in `cli/` for compatibility error mapping, unknown-field rejection, DTO validation) passed; 63 `--help` checks across compiled binaries of all 3 versions passed; local compiled CLI verified `version --json` (`stdout`, exit 0), `job ls --json --no-interactive` with empty `XDG_CONFIG_HOME` (`stderr` `usage_error`/`ERR_NOT_FOUND`, exit 2), and unknown flag (`stderr` `usage_error`/`ERR_INVALID_FLAG_VALUE`, exit 2) | Execute `job create`/`job exec`/`npx skills add` against a live backend |
| `user/file/file.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Vague space permissions (`RO`/`AO` vs. `RW`, forced RO `ImageCreate` omitted); blurred physical deletion vs. unshare/record deletion; omitted `CheckStorageQuota` conditions; wrote literal `/home/user` | `backend/internal/util/{volumes.go,quota.go}`; `backend/internal/storage/{file,upload,mkdir,remove}.go`; `backend/dao/model/const.go`; `backend/pkg/packer/buildkit.go`; `file-system-table.tsx`; `jupyter-job.tsx` (`HEAD`, `v1.4.4`, `v1.4.5`) | Added `user`/`account`/`public` permission matrix (File System vs. regular jobs vs. `ImageCreate` RO), physical delete vs. unshare/record delete, and `CheckStorageQuota` rules (enabled + non-empty `volumeMounts`, plus staged large-file upload bytes in `latest` only); kept 1GB upload limit in `v1.4.4`/`v1.4.5` | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link and `v1.4.4`/`v1.4.5` boundary checks passed | None |
| `user/file/sharefile.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Falsely claimed shared files always allow RW and picker only shows RW personal/account paths; misstated "编辑" action as "重命名" and omitted admin access; kept unmerged future promise and blurred deletion semantics | `volumes.go`; `dataset.go`; `dataset_path_policy.go` & `path_policy.go` (`v1.4.5`/`latest` only); `data-create-form.tsx`; `data-detail.tsx` (`HEAD`, `v1.4.4`, `v1.4.5`) | Clarified `editable` mount rules (`sharefile` UI defaults `editable: true`; `dataset`/`model` default `false`), read-only Files tab vs. job/File-System writes, `isrw={false}` path picker, `path-policy` note in `v1.4.5`/`latest` only, header actions, and unshare vs. record delete vs. physical delete | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link and `v1.4.4` boundary checks passed | None |
| `user/file/dataset.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Kept unmerged future acceleration/move promise and false shared-file RW comparison; omitted distinction among unshare, dataset record deletion, admin-only download deletion, and physical file deletion | `volumes.go`; `path_policy.go`; `dataset.go`; `modeldownload.go` (`canDeleteDownload`, `DeleteDownload`); `data-create-form.tsx`; `data-detail.tsx` (`HEAD`, `v1.4.4`, `v1.4.5`) | Aligned `editable` comparison with `sharefile.md`, separated unshare / dataset record delete / admin-only download task delete (stops active Job, keeps files) / physical file delete, and added `path-policy` note in `v1.4.5`/`latest` only | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link and `v1.4.4` boundary checks passed | None |
| `user/file/model.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Lacked alignment on `editable` mount rules, unshare vs. record delete vs. physical delete, admin-only download task deletion, and `v1.4.5`/`latest` path policy | `volumes.go`; `path_policy.go`; `dataset.go`; `modeldownload.go`; `data-create-form.tsx`; `data-detail.tsx` (`HEAD`, `v1.4.4`, `v1.4.5`) | Aligned `editable` mount rules, unshare / record delete / admin-only download task delete / physical file delete distinction, and `v1.4.5`/`latest`-only `path-policy` note across 4 languages | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link and `v1.4.4` boundary checks passed | None |
| `user/file/download-quota.md` (`latest`, `v1.4.5`, `v1.4.4`; `zh`, `en`, `jp`, `ko`, 12 files) | Mentioned deletion releasing quota reservations without noting download-record deletion is admin-only and keeps stored files | `backend/internal/service/model_download_quota.go`; `backend/internal/handler/modeldownload.go` (`DeleteDownload`, `canDeleteDownload`) (`HEAD`, `v1.4.4`, `v1.4.5`) | Clarified across 3 versions and 4 languages that download-record deletion is admin-only, stops any active download Job, releases the reservation, and preserves stored files | Source check across `HEAD`, `v1.4.4`, and `v1.4.5`; static link check passed | None |
| `user/quick-start/job-lifecycle.md` (`latest`, new; `zh`, `en`, `jp`, `ko`) | Missing user guide for submission rejection vs. queueing, UI lifecycle stages, extender blocking, lock extensions, billing checks, and troubleshooting | `backend/internal/handler/vcjob/{lifecycle,jupyter,custom,vcjob,phase}.go`; `backend/pkg/vcjob/admission/admission.go`; `queue_quota_service.go`; `billing_service.go`; `decision.go`; `approvalorder.go`; `backend/pkg/cleaner/delete.go`; `backend/pkg/reconciler/vcjob-reconciler.go`; `vcjob.ts`; `job-phase-badge.tsx`; `frontend/src/utils/{resource,billing}.ts`; `billing-price-preview.tsx`; `board.tsx`; `overview/*`; `detail/index.tsx`; `i18n` locales | Added 4-language lifecycle guide covering user-actionable rejection reasons (current-node/constraint placement, conditional queue quota) vs. queueing, simplified 6 user-visible stages (noting termination vs. cluster Pod reclamation progress and flexible Stopped/Released cleanup states), Queue Board inspection and enqueue blocking codes without enumerating internal check order, `Running`-only user lock request entry with `1..12h` auto-approval rule, theoretical hourly billing preview units vs. separate settlement records (running settlement when enabled plus final settlement), actions, and troubleshooting; wired into `user/quick-start/meta*.json` | Source and i18n check against `0fb8a247` (review follow-up on `7941e8e8`); static line-count and link checks (`0` broken links in prior round) | Verify live cluster phase transitions and lock-order workflows |
| `admin/more/job-cleanup.md` (`latest`, new; `zh`, `en`, `jp`, `ko`) | Missing admin guide integrating merged PR #646 cleanup policies, GPU low-utilization detection, lock protection, alert dedup, and CronJob concurrency/auditing | `cleanup_gpu.go`; `backend/pkg/cleaner/*`; `backend/pkg/cronjob/*`; `migrate.go`; `alert.go`; `backend/internal/handler/operations/{clean,cronjob,lock}.go`; `approvalorder_approve.go`; `frontend/src/routes/admin/cronjobs/*` | Added 4-language guide under `admin/more/job-cleanup`: documented saved-policy parameters, any-GPU `DCGM_FI_DEV_GPU_UTIL` detection with `insufficient_gpu_data` skips, unconfigured `clean-long-time-job` categories not cleaned, manual **Execute Now** while paused, lock filtering and pre-delete re-checks, single-policy mutual exclusion with 2m/150s timeouts, alert dedup, and execution records | Source and `cronPolicy.*` i18n check against `0fb8a247`; static line-count, link, and title-only `admin/more/meta*.json` Fumadocs auto-discovery checks passed | Verify against live CronJob/Prometheus setup |

#### Remaining Coverage Gaps (Not Yet Audited)

| Area | Current guide | Source / contract to consult | Remaining gap |
| --- | --- | --- | --- |
| Images: Dockerfile, Envd, Pip/Apt, snapshots | `user/image/`, `admin/image/` | `frontend/src/routes/portal/env/images/`; image build handlers | Consolidate duplicated introductions and refresh build-failure examples |
| Admin storage deployment | `admin/deployment/storage` | Storage deployment manifests and handlers | Audit admin storage setup against current CephFS/PVC configuration |
| Admin download quota and TensorBoard panels | `admin/more/model-download-quota`, `tensorboard-panels` | Download/quota and TensorBoard admin handlers and Chart values | Audit admin-side pages against current handlers and release tags |
| Accounts, resource quota, and end-to-end billing | `user/quick-start/user-account`; CLI account commands | `frontend/src/routes/admin/accounts/`; `backend/internal/handler/{account,quota,resource}.go`; `backend/internal/service/billing_service.go` | Add complete end-to-end quota and billing cases (unit pricing, cost estimation, settlement, insufficient-balance handling) |
| Admin approval orders and saved policy management | `admin/index`; CLI `order` / `admin-job` contracts | `backend/internal/handler/operations/`; `backend/internal/handler/approvalorder*.go`; `frontend/src/routes/admin/cronjobs/` | Document admin approval workflows and lock/policy management outside `admin/more/job-cleanup.md` |
| Monitoring and diagnosis | `user/toolbox/logger`; `user/problems/`; `admin/deployment/prometheus` | Portal/admin monitor pages; job events/logs | Expand symptom-to-event troubleshooting examples in logger, problems, and Prometheus guides |
| Scheduling | `admin/more/scheduler-extender` | Scheduler extender, queue admission, and quota logic | Translate `admin/more/scheduler-extender.mdx` (currently Chinese fallback) and audit against extender source |
| Agent, registration, and user fields | `user/crater-agent`; `admin/more/crater-agent`, `user-approval`, `external-authentication` | Agent/approval/identity configuration and forms | Synchronize docs when capabilities merge; keep unmerged features out of published guides |
| Admin cluster quick-start and deployment | `admin/quick-start`, `deploy-on-cluster` | `charts/crater/values.yaml`; deployment templates | Audit cluster installation and upgrade steps alongside `admin/chart.mdx` |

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

In CI, [`.github/workflows/docs-build.yml`](../.github/workflows/docs-build.yml) runs `pnpm test:docs`, `pnpm lint`, `pnpm build`, and then `pnpm test:docs:export` directly after the build, followed by the non-WebP image check. Run `pnpm build && pnpm test:docs:export` locally whenever modifying exported Markdown, navigation metadata, links, assets, or version manifests.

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
- Run `make pre-commit-check`, `pnpm lint`, and `pnpm tsc` in `website/` when touching the docs site, plus `pnpm build && pnpm test:docs:export` when changing pages, navigation metadata, links, assets, or export behavior.
- Check links, examples, terminology, and chart version placeholders.
- Ask the developer to manually read the changed docs and judge whether key context, steps, and operational details are complete.
- If frontend/UI docs changed, include screenshots in the PR when relevant to the user-visible behavior.
