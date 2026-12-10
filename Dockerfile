# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:26-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY ui/ ./
RUN mkdir -p /src/internal/ui && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
# Modules and compiled packages are kept in cache mounts, outside the image
# layers: a change to the source then recompiles what changed and nothing
# else. CI keeps these two mounts between runs; see the workflows.
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=ui /src/internal/ui/dist/ internal/ui/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o /planespotter ./cmd/planespotter

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /planespotter /planespotter
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/planespotter"]
CMD ["serve"]
