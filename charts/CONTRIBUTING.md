[English](CONTRIBUTING.md) | [简体中文](CONTRIBUTING.zh-CN.md)

# Contributing to Crater Helm Charts

This guide covers `charts/`, especially the `charts/crater` Helm Chart. Read the root [CONTRIBUTING.md](../CONTRIBUTING.md) first for repository workflow, branch rules, PR requirements, and cross-module constraints.

Use this file when you change chart metadata, `values.yaml`, Helm templates, dependencies, generated chart README content, or release versioning.

## Chart Files

- `charts/crater/Chart.yaml`: chart metadata and release version fields.
- `charts/crater/values.yaml`: user-facing chart configuration.
- `charts/crater/templates/`: Kubernetes manifests rendered by Helm.
- `charts/crater/README.md`: chart parameter documentation generated from metadata and values.

## Change Workflow

1. **Identify the user-facing configuration impact**. If you add, remove, rename, or change behavior/defaults for a value, treat it as a configuration change.
2. **Update the chart and docs together**. Changes to `values.yaml` parameters must be reflected in `charts/crater/README.md`.
3. **Accumulate changes until release preparation**. Development PRs keep the shared release version unchanged and accumulate template, dependency, and configuration changes until the maintenance team’s formal release. Keep `version` and `appVersion` identical.
4. **Validate rendering and docs**. PRs run `.github/workflows/helm-chart-validate.yml` for lint, template rendering, version format/consistency checks, validator tests, and a packaging smoke test. An exact `vX.Y.Z` tag starts `.github/workflows/helm-chart-publish.yml`, which checks that `version` and `appVersion` match the tag and publishes to GHCR OCI.

## Versioning

`charts/crater/Chart.yaml` uses one shared release version: `version` and `appVersion` have the same value. The maintenance team coordinates version bumps. Developers must discuss and agree on the release version with the maintenance team before changing these fields.

- Development PRs keep both version fields unchanged. Templates, dependencies, values, and other configuration changes accumulate in the repository without publishing a new Helm package for each change; synchronize `charts/crater/README.md` as they are developed. The maintenance team bumps the version during formal release preparation.
- Both fields must use the same three-part `X.Y.Z` SemVer value, without leading zeros, prerelease suffixes, or build metadata.
- When the accumulated release contains only compatible `values.yaml` changes, a patch bump may be sufficient. Breaking configuration changes require a version level appropriate to their impact.
- During formal release preparation, increase the release version to cover all changes since the previous formal release, including new frontend/backend API features or changes in API behavior. The maintenance team chooses patch, minor, or major based on the actual changes.
- Update the shared version and README in the final release-preparation commit. Once merged into `main`, confirm the merged SHA and immediately create and push the matching `v<version>` tag on that commit.
- Choose a new, unused version for each release. Published tags remain attached to their original commits; source fixes use a new version and tag.
- Administrators deploy the Chart using their environment-specific values and image tags.

CLI/backend API compatibility versions are maintained independently as the API contract changes; follow the root [CLI / Backend API Compatibility Versions](../CONTRIBUTING.md#cli--backend-api-compatibility-versions) rules.

## Compatibility With New Images

Follow the root [image compatibility rules](../CONTRIBUTING.md#image-compatibility-with-released-charts): new images should work with the current published formal Chart and its supported configuration.

- Check the released Chart's values, rendered configuration, and deployment manifests when changing configuration. Verify affected startup paths, existing functionality, and behavior when new fields are absent.
- Application defaults or opt-in features should handle missing new configuration; adding defaults only to the development Chart does not cover the released Chart.
- Every development PR states whether it supports the current formal version’s configuration files and identifies the baseline and evidence. For incompatibility, lead with the design goal, tradeoffs, and why preserving compatibility was not chosen; agree on the decision with the maintenance team and supplement it with affected versions and functionality, upgrade steps, and team decision. Synchronize the Chart README and relevant administrator docs, and carry the upgrade guidance into release notes.

## Values And Documentation

- New configuration parameters need a clear description, default value, and usage guidance/example where useful.
- New `values.yaml` entries must include accurate, clear English comments that help users understand purpose and expected value.
- Prefer maintaining `charts/crater/README.md` with `helm-docs`.
- Do not let generated chart documentation drift from `Chart.yaml` or `values.yaml`.

## Quality And Security

- Keep value names semantic and consistent with existing naming.
- Keep templates simple, robust, and readable; use Helm helpers/pipelines when they make rendered manifests safer or clearer.
- Pay attention to resource requests/limits, security-sensitive defaults, and compatibility with Kubernetes objects already managed by the chart.
- Never commit real secrets, tokens, passwords, certificates, kubeconfigs, internal-only endpoints, or production credentials.
- Placeholder secrets in examples must be visibly fake, such as `<MUSTEDIT>` or `<MASKED>`.

## Before Submitting Chart Changes

- PRs that change `charts/**` or either Helm workflow automatically run **Validate Helm Chart**. Only a matching exact `vX.Y.Z` tag starts **Publish Helm Chart**, which validates, packages, and pushes the Chart to `oci://ghcr.io/raids-lab/crater`.
- Install Helm locally and run `make -C charts pre-commit-check` to check the working tree. The root pre-commit hook runs the same command when `charts/**` changes are staged; both Helm workflows also use this entry point.
- `make -C charts lint` checks version format/equality and runs `helm lint`. `make -C charts test` runs validator regression tests, renders templates, and tests packaging in a temporary directory that is cleaned up afterward.
- Include exact commands and results in the PR description when you ran local checks.
- Confirm `version` and `appVersion` are identical when either field changes.
- Confirm `charts/crater/README.md` reflects `values.yaml` changes.
