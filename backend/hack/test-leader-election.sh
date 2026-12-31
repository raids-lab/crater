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
umask 077
: "${CRATER_TEST_KUBECONFIG:?Set CRATER_TEST_KUBECONFIG to a cluster where isolated test namespaces may be created}"
backend_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
leader_test_arch="${CRATER_TEST_ARCH:-amd64}"
case "$leader_test_arch" in amd64|arm64) ;; *) echo 'CRATER_TEST_ARCH must be amd64 or arm64' >&2; exit 1 ;; esac
leader_test_dir="$(mktemp -d)"
leader_test_ns="crater-election-test-$(openssl rand -hex 4)"
leader_test_created=0
kubectl_test() { kubectl --kubeconfig "$CRATER_TEST_KUBECONFIG" --request-timeout=30s "$@"; }
cleanup() {
    if [ "$leader_test_created" = 1 ]; then
        if ! kubectl_test delete namespace "$leader_test_ns" --wait=false --ignore-not-found; then
            printf 'Cleanup failed: delete test namespace %s after cluster connectivity recovers.\n' "$leader_test_ns" >&2
        fi
    fi
    rm -rf "$leader_test_dir"
}
trap cleanup EXIT
cd "$backend_root"
go version
GOOS=linux GOARCH="$leader_test_arch" CGO_ENABLED=0 \
    go test -c -ldflags='-w -s' -o "$leader_test_dir/leader.test" ./cmd/crater/helper
gzip -c "$leader_test_dir/leader.test" > "$leader_test_dir/leader.test.gz"
kubectl_test create namespace "$leader_test_ns"
leader_test_created=1
kubectl_test -n "$leader_test_ns" create serviceaccount crater-backend
helm template crater "$backend_root/../charts/crater" --namespace "$leader_test_ns" \
    --show-only templates/crater-backend/serviceaccount.yaml |
    awk 'BEGIN { RS="---"; ORS="---\n" } /name: crater-leader-election([[:space:]]|$)/ { print }' |
    kubectl_test apply --server-side --validate=false -f -
leader_test_access="$(openssl rand -hex 32)"
leader_test_refresh="$(openssl rand -hex 32)"
sed -E \
    -e "s/^([[:space:]]*accessTokenSecret:).*/\1 $leader_test_access/" \
    -e "s/^([[:space:]]*refreshTokenSecret:).*/\1 $leader_test_refresh/" \
    "$backend_root/etc/example-config.yaml" > "$leader_test_dir/config.yaml"
if [ -n "${CRATER_TEST_POSTGRES_DSN:-}" ]; then
    printf '%s' "$CRATER_TEST_POSTGRES_DSN" > "$leader_test_dir/postgres-dsn"
else
    : > "$leader_test_dir/postgres-dsn"
fi
kubectl_test -n "$leader_test_ns" create secret generic test-config \
    --from-file="config.yaml=$leader_test_dir/config.yaml" \
    --from-file="postgres-dsn=$leader_test_dir/postgres-dsn"
cat <<POD | kubectl_test apply --server-side --validate=false -f -
apiVersion: v1
kind: Pod
metadata:
  name: manager-tests
  namespace: $leader_test_ns
spec:
  serviceAccountName: crater-backend
  restartPolicy: Never
  nodeSelector:
    kubernetes.io/arch: $leader_test_arch
  containers:
    - name: tests
      image: busybox:1.37
      command: [sh, -ec]
      args:
        - |
          while [ ! -f /work/start ]; do sleep 1; done
          gzip -dc /work/leader.test.gz > /work/leader.test
          chmod 755 /work/leader.test
          exec /work/leader.test -test.run '^TestLeaderElection.*Integration$' -test.v -test.timeout=120s
      env:
        - name: GIN_MODE
          value: debug
        - name: CRATER_DEBUG_CONFIG_PATH
          value: /etc/config/config.yaml
        - name: CRATER_TEST_LEADER_ELECTION
          value: "1"
        - name: CRATER_TEST_POSTGRES_DSN
          valueFrom:
            secretKeyRef: {name: test-config, key: postgres-dsn}
      resources:
        requests: {cpu: 100m, memory: 128Mi}
        limits: {cpu: "1", memory: 768Mi}
      volumeMounts:
        - {name: work, mountPath: /work}
        - {name: config, mountPath: /etc/config, readOnly: true}
  volumes:
    - name: work
      emptyDir: {sizeLimit: 256Mi}
    - name: config
      secret: {secretName: test-config}
POD
kubectl_test -n "$leader_test_ns" wait --for=jsonpath='{.status.phase}'=Running \
    pod/manager-tests --timeout=120s
leader_test_uploaded=0
for _ in 1 2 3; do
    if kubectl --kubeconfig "$CRATER_TEST_KUBECONFIG" --request-timeout=2m \
        -n "$leader_test_ns" cp "$leader_test_dir/leader.test.gz" manager-tests:/work/leader.test.gz; then
        leader_test_uploaded=1
        break
    fi
    sleep 2
done
[ "$leader_test_uploaded" = 1 ]
kubectl_test -n "$leader_test_ns" exec manager-tests -- touch /work/start
leader_test_phase=''
for _ in $(seq 1 90); do
    leader_test_phase="$(kubectl_test -n "$leader_test_ns" get pod manager-tests -o jsonpath='{.status.phase}')"
    case "$leader_test_phase" in Succeeded|Failed) break ;; esac
    sleep 2
done
kubectl_test -n "$leader_test_ns" logs manager-tests
[ "$leader_test_phase" = Succeeded ]
