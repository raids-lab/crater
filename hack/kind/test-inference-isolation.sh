#!/usr/bin/env bash
# Run against a disposable cluster with an enforcing NetworkPolicy CNI.
set -euo pipefail
: "${KUBECONFIG:?set KUBECONFIG to the disposable test cluster}"
repo=$(cd "$(dirname "$0")/../.." && pwd)
backend=crater-inference-test
jobs=crater-inference-test-jobs
router=kthena-system
for ns in "$backend" "$jobs" "$router"; do
  if kubectl get namespace "$ns" --ignore-not-found -o name | grep -q .; then
    echo "Test requires an unused namespace: $ns" >&2
    exit 1
  fi
done
created=()
cleanup() {
  for ns in "${created[@]}"; do kubectl delete namespace "$ns" --wait=false >/dev/null; done
}
trap cleanup EXIT
for ns in "$backend" "$jobs" "$router"; do
  kubectl create namespace "$ns"
  created+=("$ns")
  kubectl -n "$ns" wait --for=create serviceaccount/default --timeout=90s
done

helm template crater "$repo/charts/crater" --namespace "$backend" --set namespaces.job="$jobs" \
  --set backendConfig.kthena.networkIsolation=true \
  --show-only templates/crater-backend/inference-network-policies.yaml | kubectl apply -f -

start_server() {
  local ns=$1 name=$2 labels=$3 port=$4
  kubectl -n "$ns" run "$name" --image=busybox:1.36.1 --labels="$labels" \
    --overrides="{\"spec\":{\"containers\":[{\"name\":\"server\",\"image\":\"busybox:1.36.1\",\"command\":[\"sh\",\"-c\",\"echo ready >/tmp/index.html && exec httpd -f -h /tmp -p $port\"],\"ports\":[{\"name\":\"http\",\"containerPort\":$port}]}]}}"
}
start_server "$router" router app.kubernetes.io/component=kthena-router 8080
start_server "$jobs" engine crater.raids.io/managed-by=inference-service 8000
kubectl -n "$router" expose pod router --name=kthena-router --port=80 --target-port=http
kubectl -n "$backend" run backend --image=busybox:1.36.1 --labels=app=crater-backend -- sleep 300
kubectl -n "$jobs" run training --image=busybox:1.36.1 -- sleep 300
for ns in "$backend" "$jobs" "$router"; do kubectl -n "$ns" wait --for=condition=Ready pod --all --timeout=120s; done

router_url="http://kthena-router.$router.svc/"
engine_url="http://$(kubectl -n "$jobs" get pod engine -o jsonpath='{.status.podIP}'):8000/"
expect_allowed() {
  local ns=$1 pod=$2 url=$3
  for _ in {1..10}; do
    if [[ $(kubectl -n "$ns" exec "$pod" -- wget -qO- -T 4 "$url") == ready ]]; then return; fi
    sleep 1
  done
  echo "$pod could not reach $url" >&2
  return 1
}
expect_denied() {
  local output
  if output=$(kubectl -n "$jobs" exec training -- wget -qO- -T 4 "$1" 2>&1); then
    echo "Training Pod reached $1" >&2
    return 1
  fi
  [[ "$output" == *"timed out"* || "$output" == *"Connection refused"* ]] || { echo "$output" >&2; return 1; }
}
expect_allowed "$backend" backend "$router_url"
expect_allowed "$router" router "$engine_url"
expect_denied "$router_url"
expect_denied "$engine_url"
echo "Inference NetworkPolicy passed both allowed paths and both denied paths."
