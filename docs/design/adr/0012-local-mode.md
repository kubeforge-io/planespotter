# ADR-0012: Local mode

Status: proposed, awaiting M0 review

## Must hold

The same build runs on a laptop against a kubeconfig, for development and demos.

## Decision

**One binary, three subcommands.** `planespotter serve` is what the chart runs. `planespotter local` is the same server with different defaults. `planespotter version` prints build information.

| | `serve` (in cluster) | `local` (laptop) |
| --- | --- | --- |
| Credentials | ServiceAccount token | kubeconfig, `--context` |
| Listen address | `:8080` | `127.0.0.1:8080` only |
| Leader election | on when replicas > 1 | off |
| Store | per chart values | off by default; `--store-dir` enables it |
| Access check at start | SelfSubjectAccessReview per kind | same |
| UI | embedded with `go:embed` | same |

Local mode binds to loopback only and has no flag to change that. Anyone who can reach the port sees what the kubeconfig's user can see, and on a laptop that user is often a cluster admin.

The build is CGO-free. The SQLite driver is the pure-Go `modernc.org/sqlite`, so one `go build` cross-compiles for Linux, macOS and Windows on amd64 and arm64, and the same binary runs in a distroless static image.

Distribution is a GitHub release, a Homebrew formula and a krew plugin (`kubectl planespotter`), all from the same artifacts.

## Consequences

- **Read-only still holds.** The kubeconfig user may have write access, but the client wrapper has no write methods, so local mode cannot use it.
- **Demo environment:** `hack/loadgen` against kind or envtest plus `planespotter local` is the demo, with no chart involved.
- **Cost of pure-Go SQLite:** it is slower than the C library. [ADR-0004](0004-bundled-store.md) keeps the store off the read path, so this affects history writes only, and those were measured with this driver.
