#!/usr/bin/env bash

set -euo pipefail

RELEASE_VERSION=""

usage() {
    echo "Usage: bash hack/check-chart-version.sh [--release-version <X.Y.Z>]"
    echo ""
    echo "Validate identical X.Y.Z chart version/appVersion fields."
    echo "Development PRs keep the shared Chart version unchanged."
    echo "The maintenance team bumps it during formal release preparation."
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --release-version)
            RELEASE_VERSION="${2:-}"
            if [ -z "$RELEASE_VERSION" ]; then
                usage >&2
                exit 2
            fi
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Unknown argument: $1" >&2
            usage >&2
            exit 2
            ;;
    esac
done

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

CHART_METADATA="$(cat charts/crater/Chart.yaml)"

read_chart_field() {
    # Read the top-level scalar, allowing quotes and trailing comments.
    awk -v key="$1" '
        $0 ~ "^" key ":[[:space:]]" {
            sub("^" key ":[[:space:]]*", "")
            sub(/[[:space:]]+#.*$/, "")
            sub(/[[:space:]]+$/, "")
            if ($0 ~ /^".*"$/ || $0 ~ /^\047.*\047$/) {
                $0 = substr($0, 2, length($0) - 2)
            }
            print
        }
    ' <<<"$CHART_METADATA"
}

VERSION="$(read_chart_field version)"
APP_VERSION="$(read_chart_field appVersion)"
VERSION_PATTERN='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

for version in "$VERSION" "$APP_VERSION"; do
    if [[ ! "$version" =~ $VERSION_PATTERN ]]; then
        echo "Chart version and appVersion must use X.Y.Z SemVer (no leading zeros, prerelease, or build metadata): $version" >&2
        exit 1
    fi
done

if [ "$VERSION" != "$APP_VERSION" ]; then
    echo "Chart version ($VERSION) and appVersion ($APP_VERSION) must be identical." >&2
    exit 1
fi

if [ -n "$RELEASE_VERSION" ] && [ "$VERSION" != "$RELEASE_VERSION" ]; then
    echo "Release tag version $RELEASE_VERSION does not match Chart version/appVersion $VERSION." >&2
    exit 1
fi

echo "Chart version check passed: version=appVersion=$VERSION"
