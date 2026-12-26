#!/bin/sh
set -eu
sa=/var/run/secrets/kubernetes.io/serviceaccount
url="https://kubernetes.default.svc/api/v1/namespaces/$(cat "$sa/namespace")/secrets/$RELEASE-grafana-auth"

# Keep both credentials out of command arguments, logs and temporary files.
api() {
    {
        printf 'header = "Authorization: Bearer %s"\n' "$(cat "$sa/token")"
        if [ "$1" = PATCH ]; then
            printf '%s' "$patch" | jq -Rr '"data-binary = " + @json'
        fi
    } | curl -fsS --max-time 15 --cacert "$sa/ca.crt" -K - -X "$1" \
        -H 'Content-Type: application/merge-patch+json' "$url"
}

current=$(api GET)
patch=$(printf '%s' "$current" | jq -ec --arg release "$RELEASE" --rawfile conf /legacy/nginx.conf '
    select(.metadata.annotations["crater.raids.io/grafana-migration"] == $release and .type == "Opaque"
           and .metadata.annotations["crater.raids.io/grafana-config-uid"] == env.CONFIG_UID
           and .metadata.annotations["crater.raids.io/grafana-address-sha256"] == env.ADDRESS_SHA256)
    | select(([$conf | split("\n")[] | select(test("^\\s*proxy_pass\\s+")) | sub("^\\s+";"")]) == ["proxy_pass " + env.UPSTREAM + ";"])
    | if (.data.token // "") != "" then "ready"
      else
        select((.data // {}) == {} and (.metadata.resourceVersion | length) > 0)
        | [$conf | split("\n")[] | capture("^\\s*proxy_set_header\\s+Authorization\\s+\"(?<value>[a-zA-Z0-9._+/=-]+( [a-zA-Z0-9._+/=-]+)?)\";\\s*$").value] as $values
        | select(($values | length) == 1)
        | {metadata: {resourceVersion: .metadata.resourceVersion}, data: {token: ($values[0] | @base64)}}
      end' 2>/dev/null) || { echo "Invalid migration target or legacy Grafana header" >&2; exit 1; }
[ "$patch" != '"ready"' ] || exit 0

result=$(api PATCH)
printf '%s\n%s\n' "$patch" "$result" | jq -es '.[0].data.token == .[1].data.token' >/dev/null
