VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build ui test lint

# build makes bin/planespotter with the UI embedded.
build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/planespotter ./cmd/planespotter

ui:
	cd ui && npm ci && npm run build

test: lint
	go vet ./...
	go test -race ./...

lint:
	hack/lint-readonly.sh
