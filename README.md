# Planespotter

A Kubernetes-native, read-only web UI for Crossplane. It runs in the cluster, ships as a Helm chart, and is built to stay fast and safe at tens of thousands of resources.

Plane spotters watch and log aircraft without ever touching them. Planespotter watches your control plane the same way.

## Status

**Early.** It runs on your machine against a kubeconfig or in a cluster from the Helm chart, and follows the cluster live.

- **Overview:** the platform (providers, functions, configurations, definitions, compositions, provider configs) and the workload (claims, composites, managed resources), each with how many are not ready, and the most common errors.
- **Resources:** a filterable list of every Crossplane resource with its health. Filters include `kind:`, `namespace:`, `state:`, `provider:`, `providerconfig:` and `composition:`.
- **APIs:** every CompositeResourceDefinition with the compositions that implement it and how many composites and claims exist.
- **Packages:** providers, functions and configurations, with the kinds and resources each provider is responsible for.
- **Any object's page:** conditions, the objects it relates to in Crossplane's terms (definition, composition, pipeline functions, provider, provider config, usages that protect it, the package that installed it), its live YAML, and its events. Claims and composites add a graph of what they compose, with unready resources marked.
- **Errors:** failing resources grouped by what they report.

```sh
make build
bin/planespotter local            # current kubeconfig context, http://127.0.0.1:8080
bin/planespotter local --context prod --port 9090
```

It needs `get`, `list` and `watch` on CustomResourceDefinitions and on the Crossplane kinds. Kinds it may not read are reported, not fatal. Building needs Go and Node.

### In a cluster

There is no published image or chart repository yet. Build the image, push it where your cluster can pull it, and install from the checkout:

```sh
docker build -t <registry>/planespotter:dev .
docker push <registry>/planespotter:dev
helm install planespotter charts/planespotter -n planespotter --create-namespace \
  --set image.repository=<registry>/planespotter --set image.tag=dev
kubectl -n planespotter port-forward svc/planespotter 8080:80
```

- **Access:** the chart binds the ServiceAccount to Crossplane's own `crossplane-view` ClusterRole, which follows the providers and XRDs you install and grants nothing on Secrets. It also reads Events, for the Events tab (`rbac.events`). Kinds your composites compose that are not Crossplane's, such as ConfigMaps, are added with `rbac.extraRules`.
- **Memory:** allow about 150Mi plus 2Ki per resource. The default limit of 512Mi covers 150,000.
- **Replicas:** one by default, with no write to the cluster at all. With two or more, the replicas share one set of watches through a Lease in the release namespace.
- **Authentication:** none yet. Do not expose it without something in front that has it.

| Slice | What | State |
| --- | --- | --- |
| 1 | `planespotter local`: discovery, ingest, index, list page with health and facets | Done |
| 2 | Resource page: conditions, graph and tree of what a claim or composite composes, unready resources highlighted | Done |
| 3 | Helm chart: Deployment, read-only RBAC, Lease | Done; install tested only in CI |
| 4 | Bitset-indexed lists, error clusters, live updates | Done |
| 5 | Crossplane's own model: YAML and events for any object, relations, packages, APIs, usages, overview | Done |

| Where | What |
| --- | --- |
| [docs/design](docs/design/README.md) | The design: one decision record per concern, backed by measurements at 50,000 objects |
| [docs/design/ui.md](docs/design/ui.md) | How the pages are built: the three reviews behind them, and the rules of the design system |
| [docs/design/measurements](docs/design/measurements/README.md) | The measurements and how to reproduce them |
| [hack](hack/README.md) | The load generator and benchmark harness |

## What it will do

Answer the three questions operators ask every day, faster than `kubectl` and `crossplane resource trace` combined:

- **What exists?** Every Crossplane v1 and v2 API, searchable.
- **Why isn't it Ready?** Every unhealthy node shows the path to its deepest failing descendant.
- **What depends on it?** Trees and graphs over composites, managed resources, packages and usages.

It never creates, changes or deletes anything it shows, and it never reads Secrets.
