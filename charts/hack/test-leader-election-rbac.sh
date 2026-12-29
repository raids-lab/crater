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
chart_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../crater" && pwd)"
for namespace in crater crater-system team-election-test; do
    helm template crater "$chart_dir" --namespace "$namespace" \
        --show-only templates/crater-backend/serviceaccount.yaml |
        awk -v expected="$namespace" '
            function check() {
                if ((kind == "ServiceAccount" && name == "crater-backend") ||
                    (kind == "Role" && name == "crater-leader-election") ||
                    (kind == "RoleBinding" && name == "crater-leader-election-binding")) {
                    found++
                    if (namespace != expected) {
                        print "Wrong election namespace: " kind " " namespace > "/dev/stderr"
                        failed = 1
                    }
                    if (kind == "RoleBinding" && subject_namespace != expected) {
                        print "Wrong ServiceAccount namespace: " subject_namespace > "/dev/stderr"
                        failed = 1
                    }
                }
            }
            /^---/ { check(); kind = name = namespace = subject_namespace = ""; metadata = 0 }
            /^kind:/ { kind = $2 }
            /^metadata:/ { metadata = 1; next }
            /^[^ ]/ { metadata = 0 }
            metadata && /^  name:/ { name = $2 }
            metadata && /^  namespace:/ { namespace = $2 }
            /^    namespace:/ { subject_namespace = $2 }
            END {
                check()
                if (found != 3 || failed) {
                    print "Election RBAC check failed for " expected > "/dev/stderr"
                    exit 1
                }
            }
        '
done
printf '%s\n' 'Leader election RBAC namespace tests passed.'
