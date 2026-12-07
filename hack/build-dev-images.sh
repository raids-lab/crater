#!/usr/bin/env bash

# Copyright 2026 The Crater Project Team, RAIDS-Lab
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.

# Source from a launcher that sets ROOT_DIR and loads --local-env build metadata.
build_dev_images() (
  local tag="$1" storage="${2:-false}" go_arch binary_dir image_dir
  go_arch="$(go env GOHOSTARCH)"
  image_dir="bin/dev-images"
  binary_dir="$ROOT_DIR/backend/$image_dir/bin-linux_${go_arch}"
  mkdir -p "$binary_dir"
  (
    cd "$ROOT_DIR/backend"
    export CGO_ENABLED=0 GOOS=linux GOARCH="$go_arch"
    go build -ldflags="$CRATER_BUILD_LDFLAGS" -o "$binary_dir/controller" ./cmd/crater
    go build -o "$binary_dir/migrate" ./cmd/gorm-gen/models
    go build -o "$binary_dir/model-metadata-refresh" ./cmd/model-metadata-refresh
    if [[ "$storage" == true ]]; then
      go build -ldflags="$CRATER_BUILD_LDFLAGS" -o "$binary_dir/storage-server" ./cmd/storage-server
      go build -ldflags="$CRATER_BUILD_LDFLAGS" -o "$binary_dir/model-dataset-governance" ./cmd/model-dataset-governance
    fi
  )
  docker buildx build --load --platform "linux/$go_arch" \
    --build-arg BIN_DIR="$image_dir" --tag "crater-backend:$tag" "$ROOT_DIR/backend"
  if [[ "$storage" == true ]]; then
    docker buildx build --load --platform "linux/$go_arch" \
      --build-arg BIN_DIR="$image_dir" --file "$ROOT_DIR/backend/storage-server.Dockerfile" \
      --tag "crater-storage:$tag" "$ROOT_DIR/backend"
  fi
  pnpm --dir "$ROOT_DIR/crater-agent" install --frozen-lockfile
  pnpm --dir "$ROOT_DIR/crater-agent" build
  docker build --tag "crater-agent:$tag" "$ROOT_DIR/crater-agent"
  pnpm --dir "$ROOT_DIR/frontend" install --frozen-lockfile
  pnpm --dir "$ROOT_DIR/frontend" build
  docker build --tag "crater-frontend:$tag" "$ROOT_DIR/frontend"
)
