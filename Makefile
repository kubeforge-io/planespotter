VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build ui test lint chart-test image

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
	@test -z "$$(gofmt -l cmd internal)" || { echo "gofmt needed:"; gofmt -l cmd internal; exit 1; }

# chart-test lints the chart and checks the two promises its RBAC makes:
# a default install grants read verbs only, and Secrets cannot be granted.
chart-test:
	helm lint charts/planespotter
	hack/chart-test.sh

image:
	docker build -t planespotter:$(VERSION) --build-arg VERSION=$(VERSION) .
