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
echo "Grafana Secret checks passed"
