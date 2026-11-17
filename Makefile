GO_IMAGE ?= golang:1.26-alpine
IMAGE    ?= emby-policy-proxy:local

# Use a local Go toolchain when present, otherwise run Go inside Docker.
ifeq ($(shell command -v go 2>/dev/null),)
GO := docker run --rm -u $(shell id -u):$(shell id -g) \
	-e HOME=/tmp -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e CGO_ENABLED=0 \
	-v $(CURDIR):/src -v $(CURDIR)/.cache:/cache -w /src $(GO_IMAGE) go
else
GO := go
endif

.PHONY: test vet fmt tidy build image

test: .cache
	$(GO) test ./...

vet: .cache
	$(GO) vet ./...

fmt: .cache
	$(GO) fmt ./...

tidy: .cache
	$(GO) mod tidy

build: .cache
	$(GO) build -trimpath -o bin/policy-proxy ./cmd/policy-proxy

image:
	docker build -t $(IMAGE) .

.cache:
	mkdir -p .cache
