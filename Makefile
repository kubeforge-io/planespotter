VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: build ui test lint vuln chart-test image e2e screenshots

# build makes bin/planespotter with the UI embedded.
build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/planespotter ./cmd/planespotter

ui:
	cd ui && npm ci && npm run build

test: lint
	go vet ./...
	go test -race ./...
	cd hack && go vet ./... && go test ./...

lint:
	hack/lint-readonly.sh
	@test -z "$$(gofmt -l cmd internal e2e hack)" || { echo "gofmt needed:"; gofmt -l cmd internal e2e hack; exit 1; }

# vuln reports known vulnerabilities in code that is reachable from here.
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...

# chart-test lints the chart and checks the two promises its RBAC makes:
# a default install grants read verbs only, and Secrets cannot be granted.
chart-test:
	helm lint charts/planespotter
	hack/chart-test.sh

# e2e drives the UI in a browser: the binary just built, against a fake API
# server with a fixed Crossplane installation. Needs a Chromium for
# Playwright: `cd e2e && npx playwright install chromium`, once.
e2e: build
	cd e2e && npm ci && npx playwright test

# The pictures in the README, taken of the demo cluster the fake API server
# can pretend to be. Run after a change to how a page looks.
screenshots: build
	go build -o bin/fakeapi ./e2e/fakeapi
	cd e2e && npm ci && node screenshots.mjs

image:
	docker build -t planespotter:$(VERSION) --build-arg VERSION=$(VERSION) .
