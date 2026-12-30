#!/usr/bin/env bash
# Copyright 2026 The Crater Project Team, RAIDS-Lab
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
CHART_DIR=$(cd "${SCRIPT_DIR}/../crater" && pwd)
TMP_DIR=$(mktemp -d)
trap 'rm -rf "${TMP_DIR}"' EXIT

extract_script() {
    local rendered_file=$1
    local key=$2
    local output_file=$3

    awk -v key="${key}" '
        $0 ~ "^  " key ": \\|[-+]?" {
            found = 1
            next
        }
        found && (/^  [^ ]/ || /^[^ ]/) { exit }
        found {
            sub(/^    /, "")
            print
        }
    ' "${rendered_file}" > "${output_file}"

    test -s "${output_file}"
}

helm template crater "${CHART_DIR}" \
    --show-only templates/job/custom-start-configmap.yaml > "${TMP_DIR}/custom.yaml"
helm template crater "${CHART_DIR}" \
    --show-only templates/job/unified-start-configmap.yaml > "${TMP_DIR}/unified.yaml"
extract_script "${TMP_DIR}/custom.yaml" start.sh "${TMP_DIR}/custom-start.sh"
extract_script "${TMP_DIR}/unified.yaml" unified-start.sh "${TMP_DIR}/unified-start.sh"

command -v docker >/dev/null 2>&1 || {
    echo "Docker is required for the startup-script integration test" >&2
    exit 1
}

cat > "${TMP_DIR}/run-tests.sh" <<'CONTAINER_TEST'
#!/usr/bin/env bash
set -euo pipefail

export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends \
    bash openssh-client openssh-server sshpass sudo >/dev/null

cleanup_user() {
    local user=$1
    userdel -r "${user}" >/dev/null 2>&1 || true
    groupdel "${user}" >/dev/null 2>&1 || true
}

run_ssh_server_test() {
    local script=$1
    local name=$2
    local user="crater-new-${name}"
    local port
    port=$((2200 + RANDOM % 500))
    local home="/home/${user}"
    local key="/tmp/${user}.key"
    local config="/tmp/sshd-${user}.conf"
    local pid="/tmp/sshd-${user}.pid"

    cleanup_user "${user}"
    rm -f "${key}" "${key}.pub" "${config}" "${pid}"

    NB_USER="${user}" NB_UID=1501 NB_GID=1501 NB_GROUP="${user}" \
        bash "${script}" /bin/true

    test "$(getent shadow "${user}" | cut -d: -f2)" = '*NP*'

    install -d -m 700 -o "${user}" -g "$(id -gn "${user}")" "${home}/.ssh"
    ssh-keygen -q -t ed25519 -N '' -f "${key}"
    install -m 600 -o "${user}" -g "$(id -gn "${user}")" \
        "${key}.pub" "${home}/.ssh/authorized_keys"

    mkdir -p /run/sshd
    ssh-keygen -A >/dev/null
    cat > "${config}" <<EOF
Port ${port}
ListenAddress 127.0.0.1
PidFile ${pid}
UsePAM no
PubkeyAuthentication yes
PasswordAuthentication yes
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers ${user}
AuthorizedKeysFile .ssh/authorized_keys
StrictModes yes
UseDNS no
LogLevel ERROR
EOF

    /usr/sbin/sshd -t -f "${config}"
    /usr/sbin/sshd -f "${config}"

    ssh -n -q -o BatchMode=yes -o StrictHostKeyChecking=no \
        -o UserKnownHostsFile=/dev/null -i "${key}" \
        -p "${port}" "${user}@127.0.0.1" true

    for password in '' 'definitely-wrong-password'; do
        if timeout 10 sshpass -p "${password}" ssh -n -q \
            -o PreferredAuthentications=password -o PubkeyAuthentication=no \
            -o NumberOfPasswordPrompts=1 -o StrictHostKeyChecking=no \
            -o UserKnownHostsFile=/dev/null -p "${port}" \
            "${user}@127.0.0.1" true; then
            echo "Password authentication unexpectedly succeeded for ${user}" >&2
            exit 1
        fi
    done

    kill "$(cat "${pid}")" 2>/dev/null || true
    cleanup_user "${user}"
    rm -f "${key}" "${key}.pub" "${config}" "${pid}"
}

run_existing_user_test() {
    local script=$1
    local name=$2
    local user="crater-existing-${name}"
    local group="${user}"

    cleanup_user "${user}"
    groupadd -g 1601 "${group}"
    useradd -m -u 1601 -g 1601 -s /bin/bash "${user}"
    usermod -p '!' "${user}"
    local before
    before=$(getent shadow "${user}")

    NB_USER="${user}" NB_UID=1601 NB_GID=1601 NB_GROUP="${group}" \
        bash "${script}" /bin/true

    test "$(getent shadow "${user}")" = "${before}"
    test "$(id -u "${user}")" = 1601
    test "$(id -g "${user}")" = 1601

    cleanup_user "${user}"
}

for entry in \
    "/test/custom-start.sh custom" \
    "/test/unified-start.sh unified"; do
    script=${entry% *}
    name=${entry##* }
    run_ssh_server_test "${script}" "${name}"
    run_existing_user_test "${script}" "${name}"
done

printf 'Startup script SSH integration tests passed for custom and unified modes.\n'
CONTAINER_TEST

docker run --rm \
    --volume "${TMP_DIR}:/test:ro" \
    ubuntu:24.04 \
    bash /test/run-tests.sh
