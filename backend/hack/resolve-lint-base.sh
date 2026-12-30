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

BASE_REF="${LINT_BASE_REF:-}"

usage() {
    echo "Usage: bash hack/resolve-lint-base.sh [--base <ref>]" >&2
    echo "" >&2
    echo "Resolves the git base revision used by backend lint-diff." >&2
    echo "Priority: --base / LINT_BASE_REF > main remote (raids-lab/crater) > upstream/main > origin/main > main." >&2
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --base)
            BASE_REF="${2:-}"
            if [ -z "$BASE_REF" ]; then
                usage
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
            usage
            exit 2
            ;;
    esac
done

verify_commit() {
    git rev-parse --verify "$1^{commit}" >/dev/null 2>&1
}

if [ -n "$BASE_REF" ]; then
    if verify_commit "$BASE_REF"; then
        echo "$BASE_REF"
        exit 0
    fi
    echo "Specified lint base ref not found: $BASE_REF" >&2
    exit 1
fi

# Prefer a remote pointing to the authoritative raids-lab/crater repository.
while IFS= read -r remote; do
    [ -n "$remote" ] || continue
    url="$(git remote get-url "$remote" 2>/dev/null || true)"
    if printf '%s\n' "$url" | grep -Eiq 'github\.com[:/]raids-lab/crater(\.git)?$'; then
        if verify_commit "${remote}/main"; then
            echo "${remote}/main"
            exit 0
        fi
    fi
done < <(git remote 2>/dev/null || true)

# Fall back to common branch refs when working with a single fork remote or local main.
for candidate in upstream/main origin/main main; do
    if verify_commit "$candidate"; then
        echo "$candidate"
        exit 0
    fi
done

echo "Unable to resolve a base ref for lint-diff. Fetch main or pass LINT_BASE_REF=<ref>." >&2
exit 1
