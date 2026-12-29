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

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RESOLVER="${SCRIPT_DIR}/resolve-lint-base.sh"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

init_repo() {
    local dir="$1"
    mkdir -p "$dir"
    git -C "$dir" init -q -b main
    git -C "$dir" config user.name "Test User"
    git -C "$dir" config user.email "test@example.com"
    echo "init" > "${dir}/README.md"
    git -C "$dir" add README.md
    git -C "$dir" commit -q -m "chore: init"
}

assert_eq() {
    local actual="$1"
    local expected="$2"
    local label="$3"
    if [ "$actual" != "$expected" ]; then
        echo "FAIL [${label}]: got '${actual}', want '${expected}'" >&2
        exit 1
    fi
}

# 1. Explicit --base / LINT_BASE_REF takes highest precedence.
REPO1="${TMP_DIR}/explicit"
init_repo "$REPO1"
HEAD_SHA="$(git -C "$REPO1" rev-parse HEAD)"
got="$(cd "$REPO1" && LINT_BASE_REF="" bash "$RESOLVER" --base "$HEAD_SHA")"
assert_eq "$got" "$HEAD_SHA" "explicit --base"
got="$(cd "$REPO1" && LINT_BASE_REF="$HEAD_SHA" bash "$RESOLVER")"
assert_eq "$got" "$HEAD_SHA" "explicit LINT_BASE_REF"

# 2. Recommended dual-remote setup: origin=raids-lab/crater, myfork=user fork.
REPO2="${TMP_DIR}/origin-main-repo"
init_repo "$REPO2"
REPO2_SHA="$(git -C "$REPO2" rev-parse HEAD)"
git -C "$REPO2" remote add origin https://github.com/raids-lab/crater.git
git -C "$REPO2" remote add myfork git@github.com:someone/crater.git
git -C "$REPO2" update-ref refs/remotes/origin/main "$REPO2_SHA"
git -C "$REPO2" update-ref refs/remotes/myfork/main "$REPO2_SHA"
got="$(cd "$REPO2" && LINT_BASE_REF="" bash "$RESOLVER")"
assert_eq "$got" "origin/main" "origin points to raids-lab/crater"

# 3. Fork-first dual-remote setup: origin=user fork, upstream=raids-lab/crater.
REPO3="${TMP_DIR}/upstream-main-repo"
init_repo "$REPO3"
REPO3_SHA="$(git -C "$REPO3" rev-parse HEAD)"
git -C "$REPO3" remote add origin git@github.com:someone/crater.git
git -C "$REPO3" remote add upstream https://github.com/raids-lab/crater.git
git -C "$REPO3" update-ref refs/remotes/origin/main "$REPO3_SHA"
git -C "$REPO3" update-ref refs/remotes/upstream/main "$REPO3_SHA"
got="$(cd "$REPO3" && LINT_BASE_REF="" bash "$RESOLVER")"
assert_eq "$got" "upstream/main" "upstream points to raids-lab/crater"

# 4. Single-remote fork setup: origin only.
REPO4="${TMP_DIR}/single-fork"
init_repo "$REPO4"
REPO4_SHA="$(git -C "$REPO4" rev-parse HEAD)"
git -C "$REPO4" remote add origin git@github.com:someone/crater.git
git -C "$REPO4" update-ref refs/remotes/origin/main "$REPO4_SHA"
got="$(cd "$REPO4" && LINT_BASE_REF="" bash "$RESOLVER")"
assert_eq "$got" "origin/main" "single fork remote falls back to origin/main"

# 5. Local-only repo without remotes falls back to local main.
REPO5="${TMP_DIR}/local-only"
init_repo "$REPO5"
got="$(cd "$REPO5" && LINT_BASE_REF="" bash "$RESOLVER")"
assert_eq "$got" "main" "local-only repo falls back to main"

# 6. Invalid explicit ref fails clearly.
if (cd "$REPO5" && LINT_BASE_REF="nonexistent-ref" bash "$RESOLVER" >/dev/null 2>&1); then
    echo "FAIL [invalid ref]: expected failure for nonexistent ref" >&2
    exit 1
fi

echo "resolve-lint-base tests passed."
