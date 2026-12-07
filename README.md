# Planespotter

A Kubernetes-native, read-only web UI for Crossplane. It runs in the cluster, ships as a Helm chart, and is built to stay fast and safe at tens of thousands of resources.

Plane spotters watch and log aircraft without ever touching them. Planespotter watches your control plane the same way.

## Status

**Design phase (M0).** There is no product code and nothing to install yet.

| Where | What |
| --- | --- |
| [docs/design](docs/design/README.md) | The design: one decision record per concern, backed by measurements at 50,000 objects |
| [docs/design/measurements](docs/design/measurements/README.md) | The measurements and how to reproduce them |
| [hack](hack/README.md) | The load generator and benchmark harness |

## What it will do

Answer the three questions operators ask every day, faster than `kubectl` and `crossplane resource trace` combined:

- **What exists?** Every Crossplane v1 and v2 API, searchable.
- **Why isn't it Ready?** Every unhealthy node shows the path to its deepest failing descendant.
- **What depends on it?** Trees and graphs over composites, managed resources, packages and usages.

It never creates, changes or deletes anything it shows, and it never reads Secrets.
