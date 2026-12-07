VERSION ?= $(shell cat VERSION)
IMAGE ?= ghcr.io/raids-lab/crater-device-observer

.PHONY: test build image

test:
	go test -race ./...
	go vet ./...

build:
	mkdir -p build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o build/device-observer-amd64 ./cmd/device-observer
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o build/device-observer-arm64 ./cmd/device-observer

image:
	docker build --platform linux/amd64 --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION)-amd64 .
	docker build --platform linux/arm64 --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION)-arm64 .
