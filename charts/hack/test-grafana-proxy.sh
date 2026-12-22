#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
enabled=(helm template crater crater --set grafanaProxy.enable=true)
rendered=$("${enabled[@]}" --set grafanaProxy.existingSecretName=monitor-auth)
for expected in 'name: "monitor-auth"' 'key: token' 'value: "^GRAFANA_TOKEN$"' 'mountPath: /etc/nginx/templates' 'proxy_set_header Authorization "${GRAFANA_TOKEN}";'; do
    grep -Fq "$expected" <<< "$rendered"
done

for option in grafanaProxy.existingSecretName= grafanaProxy.token=old-test-value; do
    if output=$("${enabled[@]}" --set "$option" 2>&1); then
        echo "Expected rejection for $option" >&2
        exit 1
    fi
    grep -Fq 'grafanaProxy.existingSecretName' <<< "$output"
    ! grep -Fq 'old-test-value' <<< "$output" || exit 1
done
# Offline rendering has no legacy ConfigMap. Do not schedule an unstartable Job.
if output=$("${enabled[@]}" --is-upgrade --set-string grafanaProxy.token=old-test-value 2>&1); then
    exit 1
fi
grep -Fq 'grafanaProxy.existingSecretName' <<< "$output"
! grep -Fq 'old-test-value' <<< "$output" || exit 1
external=$("${enabled[@]}" --is-upgrade --set grafanaProxy.existingSecretName=monitor-auth)
disabled=$(helm template crater crater --is-upgrade)
if grep -Fq 'grafana-migrate-' <<< "$external$disabled"; then
    echo "Unexpected migration Job" >&2
    exit 1
fi
echo "Grafana Secret checks passed"
