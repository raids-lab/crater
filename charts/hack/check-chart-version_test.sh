#!/usr/bin/env bash

# Copyright 2026 The Crater Project Team, RAIDS-Lab
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

CHECKER="$(cd "$(dirname "$0")" && pwd)/check-chart-version.sh"
TEST_DIR="$(mktemp -d)"
trap 'rm -rf "$TEST_DIR"' EXIT
# Do not inherit an outer repository index or worktree during hook execution.
unset $(git rev-parse --local-env-vars)
cd "$TEST_DIR"
git init -q
mkdir -p charts/crater/templates

write_versions() {
    printf 'version: %s\nappVersion: "%s"\n' "$1" "$2" > charts/crater/Chart.yaml
}

expect_pass() {
    if ! bash "$CHECKER" "$@" > result.log 2>&1; then
        cat result.log >&2
        exit 1
    fi
}

expect_fail() {
    local expected="$1"
    shift
    if bash "$CHECKER" "$@" > result.log 2>&1; then
        echo "Expected rejection: $expected" >&2
        exit 1
    fi
    if ! grep -Fq "$expected" result.log; then
        cat result.log >&2
        exit 1
    fi
}

# A shallow checkout without a base branch can validate unchanged versions.
write_versions 1.4.5 1.4.5
git add charts/crater/Chart.yaml
expect_pass
expect_pass --release-version 1.4.5
expect_fail 'does not match' --release-version 1.4.6
expect_fail 'Usage:' --release-version ''

# Daily values/template edits pass with the existing version.
printf 'replicas: 2\n' > charts/crater/values.yaml
printf '# Updated template\n' > charts/crater/templates/deployment.yaml
git add charts
expect_pass

# Validate working-tree metadata regardless of what is staged.
write_versions 1.4.6 1.4.5
expect_fail 'must be identical'
git add charts/crater/Chart.yaml
write_versions 1.4.6 1.4.6
expect_pass

for invalid in 01.2.3 1.02.3 1.2.03 1.2 1.2.3.4 v1.2.3 1.2.3-rc.1 1.2.3+dev text ''; do
    write_versions "$invalid" "$invalid"
    expect_fail 'must use X.Y.Z SemVer'
done

write_versions 0.0.0 0.0.0
expect_pass
printf "version: '2.0.0' # release\nappVersion: \"2.0.0\" # release\n" > charts/crater/Chart.yaml
expect_pass --release-version 2.0.0
printf 'version: 2.0.0\n' > charts/crater/Chart.yaml
expect_fail 'must use X.Y.Z SemVer'
printf 'appVersion: 2.0.0\n' > charts/crater/Chart.yaml
expect_fail 'must use X.Y.Z SemVer'
write_versions 2.0.0 2.0.0
printf 'version: 3.0.0\n' >> charts/crater/Chart.yaml
expect_fail 'must use X.Y.Z SemVer'

echo 'Chart version tests passed.'
