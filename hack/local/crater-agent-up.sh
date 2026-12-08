#!/usr/bin/env bash

# Copyright 2026 The Crater Project Team, RAIDS-Lab
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.

set -euo pipefail

export PATH="${HOME}/.local/bin:${PATH}"

readonly ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
# shellcheck source=../build-dev-images.sh
source "$ROOT_DIR/hack/build-dev-images.sh"

readonly COMPOSE_FILE="$ROOT_DIR/hack/local/compose.yaml"
readonly RUNTIME_DIR="${TMPDIR:-/tmp}/crater-agent-local-${UID}"
readonly RUNTIME_ENV="$RUNTIME_DIR/compose.env"
readonly FLAT_KUBECONFIG="$RUNTIME_DIR/kubeconfig"

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    printf 'Required command not found: %s\n' "$1" >&2
    exit 1
  fi
}

prepare_runtime_config() {
  umask 077
  local source_kubeconfig="${KUBECONFIG:-}"
  local backend_config="${CRATER_LOCAL_BACKEND_CONFIG:-$ROOT_DIR/backend/etc/debug-config.yaml}"

  if [[ -z "$source_kubeconfig" || "$source_kubeconfig" == *:* ]]; then
    printf 'Set KUBECONFIG to one kubeconfig file for the external cluster.\n' >&2
    exit 1
  fi
  if [[ "${CRATER_LOCAL_ALLOW_EXTERNAL_CLUSTER:-}" != "true" ]]; then
    printf '%s\n' \
      'This mode starts Crater controllers against the external cluster.' \
      'Stop any conflicting local backend, then set CRATER_LOCAL_ALLOW_EXTERNAL_CLUSTER=true.' >&2
    exit 1
  fi
  if [[ ! -f "$source_kubeconfig" ]]; then
    printf 'Kubeconfig does not exist: %s\n' "$source_kubeconfig" >&2
    exit 1
  fi
  if [[ ! -f "$backend_config" ]]; then
    printf 'Backend configuration does not exist: %s\n' "$backend_config" >&2
    exit 1
  fi

  mkdir -p "$RUNTIME_DIR"
  kubectl --kubeconfig "$source_kubeconfig" config view \
    --raw --flatten --minify >"$FLAT_KUBECONFIG"
  chmod 600 "$FLAT_KUBECONFIG"

  local internal_token
  local context_signing_key
  local encryption_key
  internal_token="$(openssl rand -hex 32)"
  context_signing_key="$(openssl rand -hex 32)"
  encryption_key="${CRATER_AGENT_ENCRYPTION_KEY:-}"
  if [[ "${#encryption_key}" -ne 32 ]]; then
    printf '%s\n' \
      'Set CRATER_AGENT_ENCRYPTION_KEY to the 32-character key used by the target database.' \
      'The local deployment refuses to generate a temporary database encryption key.' >&2
    exit 1
  fi
  {
    printf 'CRATER_AGENT_INTERNAL_TOKEN=%s\n' "$internal_token"
    printf 'CRATER_AGENT_CONTEXT_SIGNING_KEY=%s\n' "$context_signing_key"
    printf 'CRATER_AGENT_ENCRYPTION_KEY=%s\n' "$encryption_key"
    printf 'CRATER_AGENT_PREVIOUS_ENCRYPTION_KEYS=%s\n' \
      "${CRATER_AGENT_PREVIOUS_ENCRYPTION_KEYS:-}"
    printf 'CRATER_LOCAL_BACKEND_CONFIG=%s\n' "$backend_config"
    printf 'CRATER_LOCAL_KUBECONFIG=%s\n' "$FLAT_KUBECONFIG"
    printf 'CRATER_LOCAL_HTTP_PORT=%s\n' "${CRATER_LOCAL_HTTP_PORT:-5180}"
    printf 'CRATER_LOCAL_BACKEND_PORT=%s\n' "${CRATER_LOCAL_BACKEND_PORT:-8098}"
  } >"$RUNTIME_ENV"
  chmod 600 "$RUNTIME_ENV"
}

run_database_migrations() {
  if [[ "${CRATER_LOCAL_RUN_MIGRATIONS:-false}" != "true" ]]; then
    return
  fi
  local backend_config="${CRATER_LOCAL_BACKEND_CONFIG:-$ROOT_DIR/backend/etc/debug-config.yaml}"
  docker run --rm \
    --entrypoint /migrate \
    --env-file "$RUNTIME_ENV" \
    --volume "$backend_config:/etc/config/config.yaml:ro" \
    crater-backend:local
}

main() {
  for command_name in docker kubectl openssl go pnpm; do
    require_command "$command_name"
  done
  docker compose version >/dev/null
  docker buildx version >/dev/null
  docker info >/dev/null

  prepare_runtime_config

  local version_env
  version_env="$(cd "$ROOT_DIR" && bash hack/set-build-version.sh --local-env)"
  eval "$version_env"
  build_dev_images local
  run_database_migrations

  docker compose --env-file "$RUNTIME_ENV" --file "$COMPOSE_FILE" \
    up --detach --remove-orphans
  "$ROOT_DIR/hack/local/crater-agent-smoke.sh"

  printf '\nCrater local deployment: http://localhost:%s\n' "${CRATER_LOCAL_HTTP_PORT:-5180}"
  printf 'Backend health endpoint: http://localhost:%s/healthz\n' \
    "${CRATER_LOCAL_BACKEND_PORT:-8098}"
  printf 'The backend is using cluster context: '
  kubectl --kubeconfig "$FLAT_KUBECONFIG" config current-context
}

main "$@"
