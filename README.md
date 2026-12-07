# Planespotter

A Kubernetes-native, read-only web UI for Crossplane. It runs in the cluster, ships as a Helm chart, and is built to stay fast and safe at tens of thousands of resources.

Plane spotters watch and log aircraft without ever touching them. Planespotter watches your control plane the same way.

## Status

**Early.** The first slice works: run it on your machine against a kubeconfig and get a filterable list of every Crossplane resource with its health, and for any claim or composite a graph of what it composes with the resources that are not ready marked. There is no Helm chart yet.

```sh
make build
bin/planespotter local            # current kubeconfig context, http://127.0.0.1:8080
bin/planespotter local --context prod --port 9090
```

It needs `get`, `list` and `watch` on CustomResourceDefinitions and on the Crossplane kinds. Kinds it may not read are reported, not fatal. Building needs Go and Node.

| Slice | What | State |
| --- | --- | --- |
| 1 | `planespotter local`: discovery, ingest, index, list page with health and facets | Done |
| 2 | Resource page: conditions, graph and tree of what a claim or composite composes, unready resources highlighted | Done |
| 3 | Helm chart: Deployment, read-only RBAC, Lease | Next |
| 4 | Faceted search at scale, error clusters, live updates | |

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
