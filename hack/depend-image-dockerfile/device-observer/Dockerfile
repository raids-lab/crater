# syntax=docker/dockerfile:1
ARG GO_IMAGE=golang:1.26.1-alpine
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION:-$(cat VERSION)}" -o /out/device-observer ./cmd/device-observer

FROM scratch
COPY --from=builder /out/device-observer /device-observer
ENTRYPOINT ["/device-observer"]
