#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
render() {
    helm template crater crater --set grafanaProxy.enable=true "$@"
}

token="Bearer test-token"
encoded=$(printf %s "$token" | base64)
for mode in install upgrade; do
    flags=()
    if [[ $mode == upgrade ]]; then
        flags+=(--is-upgrade)
    fi
    managed=$(render "${flags[@]}" --set-string grafanaProxy.token="$token")
    grep -Fq 'name: crater-grafana-proxy-auth' <<< "$managed"
    grep -Fq 'name: "crater-grafana-proxy-auth"' <<< "$managed"
    grep -Fq "token: \"$encoded\"" <<< "$managed"
    grep -Fq 'checksum/secret:' <<< "$managed"

    external=$(render "${flags[@]}" --set grafanaProxy.existingSecretName=monitor-auth)
    grep -Fq 'name: "monitor-auth"' <<< "$external"
    override=$(render "${flags[@]}" --set grafanaProxy.existingSecretName=monitor-auth --set-string grafanaProxy.token="$token")
    [[ "$override" == "$external" ]]
    if grep -Fq 'crater-grafana-proxy-auth' <<< "$external"; then
        exit 1
    fi

    for rendered in "$managed" "$external"; do
        grep -Fq 'key: token' <<< "$rendered"
        grep -Fq 'value: "^GRAFANA_TOKEN$"' <<< "$rendered"
        grep -Fq 'proxy_set_header Authorization "${GRAFANA_TOKEN}";' <<< "$rendered"
        if grep -Fq -e "$token" -e 'grafana-migrate-' <<< "$rendered"; then
            exit 1
        fi
    done
    if render "${flags[@]}" > /dev/null 2>&1; then
        echo "Expected placeholder credentials to be rejected" >&2
        exit 1
    fi
done

rotated=$(render --is-upgrade --set-string grafanaProxy.token="Bearer replacement")
[[ $(grep 'checksum/secret:' <<< "$managed") != "$(grep 'checksum/secret:' <<< "$rotated")" ]]
disabled=$(helm template crater crater --set grafanaProxy.enable=false)
if grep -Fq 'crater-grafana-proxy-auth' <<< "$disabled"; then
    exit 1
fi
echo "Grafana Secret checks passed"
