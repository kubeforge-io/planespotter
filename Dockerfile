# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:26-alpine AS ui
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
RUN mkdir -p /src/internal/ui && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=ui /src/internal/ui/dist/ internal/ui/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o /planespotter ./cmd/planespotter

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /planespotter /planespotter
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/planespotter"]
CMD ["serve"]
