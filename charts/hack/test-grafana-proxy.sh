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

    grep -Fq 'key: token' <<< "$managed"
    grep -Fq 'value: "^GRAFANA_TOKEN$"' <<< "$managed"
    grep -Fq 'proxy_set_header Authorization "${GRAFANA_TOKEN}";' <<< "$managed"
    if grep -Fq -e "$token" -e 'grafana-migrate-' <<< "$managed"; then
        exit 1
    fi

    for invalid in "" "<MASKED>" $'Bearer test-token\n' $'Bearer test\r\ntoken'; do
        if output=$(render "${flags[@]}" --set-string grafanaProxy.token="$invalid" 2>&1); then
            echo "Expected invalid Grafana credentials to be rejected on $mode" >&2
            exit 1
        fi
        grep -Fq 'Set grafanaProxy.token' <<< "$output"
    done
done

rotated=$(render --is-upgrade --set-string grafanaProxy.token="Bearer replacement")
[[ $(grep 'checksum/secret:' <<< "$managed") != "$(grep 'checksum/secret:' <<< "$rotated")" ]]
disabled=$(helm template crater crater --set grafanaProxy.enable=false)
if grep -Fq 'crater-grafana-proxy-auth' <<< "$disabled"; then
    exit 1
fi
echo "Grafana Secret checks passed"
