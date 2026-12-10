# Planespotter

A read-only web UI for Crossplane that runs in your cluster. It answers the three questions a platform team asks every day:

- **What exists?** Every claim, composite, managed resource, package, definition and composition, filterable.
- **Why isn't it ready?** Conditions, events and the tree of what a composite composes, with the unready resources marked.
- **What does it hang together with?** The definition, composition, functions, provider, provider config and usages behind any object.

Plane spotters watch and log aircraft without ever touching them. Planespotter treats your control plane the same way: it never creates, changes or deletes anything, and it never reads Secrets.

![The overview: how much of the control plane is ready, a map of what runs by provider, kind, API or namespace, the platform's six checks, and the last day of changes](docs/images/overview.png)

- [A look](#a-look)
- [Install](#install)
- [Configure](#configure)
- [Metrics and alerts](#metrics-and-alerts)
- [What it may do in your cluster](#what-it-may-do-in-your-cluster)
- [Run it on your machine](#run-it-on-your-machine)
- [Develop](#develop)
- [Contribute](#contribute)
- [Release](#release)
- [Licence](#licence)

## What you get

| Page | What it shows |
| --- | --- |
| Overview | How much of the cluster is ready, a map of what runs where every tile opens the list behind it, six platform checks, the last 24 hours of changes, the most common errors |
| Resources | Every Crossplane resource with its health. Grouped the way Crossplane groups them: claims, composites, managed resources, provider configs, packages, API definitions. The filter suggests what it can filter on as you type, and the values each key has |
| APIs | Every CompositeResourceDefinition, the compositions behind it, and how many composites and claims use it |
| Packages | Providers, functions and configurations, with the kinds and resources each provider answers for |
| Errors | Failing resources grouped by what they report |
| Any object | Conditions, related objects, live YAML and events. Claims and composites add a graph and a tree of what they compose; compositions and operations add their function pipeline, step by step |

It follows the cluster live and works with Crossplane v1 and v2. It is built for large control planes: memory is about 150Mi plus 2Ki per resource, so the default 512Mi limit covers 150,000 resources.

## A look

**Filter by typing.** The box offers the keys that match a word, then the values a key has in what is listed, with how many of each.

![Managed resources ordered worst first, with the filter suggesting namespaces and their counts](docs/images/filter.png)

**See what a composite is made of, and which part is not ready.** The graph pans and zooms, and steps through the failing resources one at a time.

![A composite that is not ready: the one cause above, and its graph below with the failing bucket selected and its error beside it](docs/images/composite.png)

**Read a composition as the pipeline it is.** Each step, the function it calls, and whether that function is installed and healthy.

![A composition's pipeline, step by step](docs/images/pipeline.png)

The screenshots are of a made-up cluster of about a thousand resources that the test suite's fake API server can pretend to be. `make screenshots` takes them again.

## Install

Each release publishes two artifacts with the same version. Both are public: no account or pull secret is needed.

| Artifact | Reference |
| --- | --- |
| Chart | `oci://ghcr.io/kubeforge-io/charts/planespotter` |
| Image (amd64, arm64) | `ghcr.io/kubeforge-io/planespotter` |

Crossplane must already be installed. The chart binds to Crossplane's `crossplane-view` ClusterRole.

### Helm

```sh
helm install planespotter oci://ghcr.io/kubeforge-io/charts/planespotter --version 0.2.1 \
  -n planespotter --create-namespace
kubectl -n planespotter port-forward svc/planespotter 8080:80
```

Then open http://127.0.0.1:8080.

### Flux

```yaml
apiVersion: source.toolkit.fluxcd.io/v1
kind: OCIRepository
metadata:
  name: planespotter
  namespace: planespotter
spec:
  interval: 1h
  url: oci://ghcr.io/kubeforge-io/charts/planespotter
  ref:
    semver: 0.2.x
---
apiVersion: helm.toolkit.fluxcd.io/v2
kind: HelmRelease
metadata:
  name: planespotter
  namespace: planespotter
spec:
  interval: 1h
  chartRef:
    kind: OCIRepository
    name: planespotter
  values:
    clusterName: prod-westeurope
```

`chartRef` needs Flux 2.3 or later. On a Flux that does not serve `OCIRepository` as `v1` yet, use `source.toolkit.fluxcd.io/v1beta2`.

## Configure

The values that matter. All of them are in the [chart's README](charts/planespotter/README.md). A value the chart does not know is rejected.

| Value | Default | What it does |
| --- | --- | --- |
| `clusterName` | `""` | Name shown in the UI, to tell clusters apart |
| `replicaCount` | `1` | Two or more share one set of watches through a Lease. They add availability, not capacity |
| `resources.limits.memory` | `512Mi` | Allow 150Mi plus 2Ki per resource. The Go heap limit follows it |
| `qps` | `50` | Requests per second to the API server, at most |
| `rbac.crossplaneViewRole` | `crossplane-view` | The ClusterRole that grants read access to Crossplane's kinds. The chart binds the role you name and cannot see what it grants, so it must be one that only reads; the well-known admin and edit roles are refused. Set to `""` if you run Crossplane without its RBAC manager |
| `rbac.events` | `true` | Read Events, for the Events tab |
| `rbac.extraRules` | `[]` | Read access to kinds your composites compose that are not Crossplane's, such as ConfigMaps. Only `get`, `list` and `watch`; Secrets, wildcards and subresources are refused |
| `imagePullSecrets` | `[]` | Pull secrets for the image |
| `httpRoute.enabled` | `false` | A Gateway API HTTPRoute to your Gateway, named in `httpRoute.parentRefs`. See the warning below first |
| `ingress.enabled` | `false` | A classic Ingress, for clusters without a Gateway |
| `networkPolicy.enabled` | `false` | Only the replicas and the peers in `networkPolicy.ingressFrom` may connect to the pods |

Behind a Gateway, with the gateway's namespace let through the NetworkPolicy:

```yaml
values:
  httpRoute:
    enabled: true
    parentRefs:
      - name: internal
        namespace: gateway-system
    hostnames:
      - planespotter.example.com
  networkPolicy:
    enabled: true
    ingressFrom:
      - namespaceSelector:
          matchLabels:
            kubernetes.io/metadata.name: gateway-system
```

> **There is no authentication.** Anyone who can reach the service can read everything Planespotter can. Keep it behind `kubectl port-forward`, or put a proxy that authenticates in front of it before exposing it.

The first sync takes about 20 seconds per 50,000 resources; the pod is not ready until it is done. Kinds it may not read are reported at `/api/v1/kinds` as `forbidden`, and everything else keeps working.

## Metrics and alerts

`/metrics` answers in the Prometheus text format, on the same port as the UI. It holds counts, never a series per resource, so what Prometheus stores grows with the kinds and namespaces of a cluster and not with its resources.

| Metric | Labels | What it counts |
| --- | --- | --- |
| `planespotter_resources` | `category`, `group`, `kind`, `provider`, `state`, `synced`, `ready` | Resources by kind |
| `planespotter_namespace_resources` | `namespace`, `category`, `state`, `synced`, `ready` | The same resources by namespace |
| `planespotter_kinds` | `state` | Kinds followed, by how reading them goes. `forbidden` is one RBAC refuses |
| `planespotter_objects` | | Everything read |
| `planespotter_index_ready` | | `1` once the first sync is done. Until then the counts are partial |
| `planespotter_build_info` | `version`, `cluster` | Always `1` |

The label values are the ones the filter takes: `state` is `healthy`, `unhealthy`, `unknown` (not ready yet), `deleting` or `inactive`; `synced` and `ready` are `true`, `false` or `unknown`; `category` is `claim`, `composite`, `managed` and the others of the resource list. A label with no value is left out. A count that reaches zero has no series, so write alerts as a `sum`, which is then empty and resolves:

```yaml
- alert: CrossplaneResourcesNotSynced
  # Crossplane could not apply what was asked for. This does not heal by waiting.
  expr: sum by (provider, group, kind) (planespotter_resources{synced="false"}) > 0 and on() planespotter_index_ready == 1
  for: 15m
- alert: CrossplanePackageUnhealthy
  expr: sum by (kind) (planespotter_resources{category="package", state="unhealthy"}) > 0
  for: 10m
- alert: PlanespotterCannotReadKinds
  expr: sum(planespotter_kinds{state=~"forbidden|failed"}) > 0
  for: 30m
```

To have it scraped, annotate the pods through `podAnnotations` (`prometheus.io/scrape: "true"`, `prometheus.io/port: "8080"`) or point a PodMonitor at the port named `http`. Scrape the pods, not the Service: with several replicas each answers for itself, and only the one watching the cluster reports resources, so a `sum` over the pods is right. With `networkPolicy.enabled`, let Prometheus in through `networkPolicy.ingressFrom`. Like the rest, `/metrics` is not authenticated, and it names kinds and namespaces, never resources.

## What it may do in your cluster

| Promise | How it is kept |
| --- | --- |
| Skips what is not a resource | The input schemas functions install as CRDs are never objects, so they are not watched |
| Reads only | The rules the chart writes grant `get`, `list` and `watch`, with the verbs fixed in the template; beyond those it binds one role you name, `crossplane-view` by default. The one client that reaches the API server can only send GET. The UI's own API answers anything but GET with 405. CI checks all three |
| Never reads Secrets | Secrets are refused in code whatever RBAC allows, the chart rejects a rule that names them, and `crossplane-view` grants nothing on them |
| No write with one replica | A single replica writes nothing at all |
| One write with several | A Lease in its own namespace, by name, so the replicas agree which of them watches the cluster |

How each of these is built is in [docs/architecture.md](docs/architecture.md#read-only-by-construction).

## Run it on your machine

Against whatever your kubeconfig points at, serving on localhost only:

```sh
make build                                   # needs Go and Node
bin/planespotter local                       # current context, http://127.0.0.1:8080
bin/planespotter local --context prod --port 9090
```

It needs `get`, `list` and `watch` on CustomResourceDefinitions and the Crossplane kinds.

## Develop

```sh
make build        # UI and binary, into bin/planespotter
make test         # read-only lint, gofmt, go vet, go test -race
make chart-test   # helm lint and the chart's RBAC promises (needs helm)
make e2e          # the UI in a browser, against a fake API server (needs a Chromium for Playwright)
make screenshots  # the pictures in this README, taken again (needs the same)
make image        # the container image (needs Docker)
```

CI runs on pull requests and on `main`. On a work branch it is started by hand:

```sh
gh workflow run ci.yaml --ref <branch>                    # tests and chart checks
gh workflow run ci.yaml --ref <branch> -f install=true    # and an install into kind with Crossplane
gh workflow run ci.yaml --ref <branch> -f snapshot=true   # and publish the branch as 0.0.0-g<commit>
```

Dependencies are updated by Dependabot. Every Monday it opens one pull request with all updates (Go modules, UI packages, GitHub Actions, base images); CI runs on it, including the install into kind, and merges it when everything passes. A major version is left open with a comment. The configuration is [.github/dependabot.yml](.github/dependabot.yml).

| Where | What |
| --- | --- |
| [docs/architecture.md](docs/architecture.md) | How it reads a cluster, what it keeps, and why it is built that way |
| [docs/ui.md](docs/ui.md) | How the pages are built and the rules of the design system |
| [docs/benchmarks](docs/benchmarks/README.md) | The measurements behind the design, at 50,000 objects, and how to reproduce them |
| [hack](hack/README.md) | Load generator, benchmark harness, and the checks CI runs |

## Contribute

Issues and pull requests are open to everyone. [CONTRIBUTING.md](CONTRIBUTING.md) says how to build, test and what a change has to hold to.

## Release

A release is a tag on `main`:

```sh
git tag v0.1.0 && git push origin v0.1.0
```

The [release workflow](.github/workflows/release.yaml) tests the commit, publishes the image and the chart under that version, installs both from the registry into a kind cluster with Crossplane, and only then creates the GitHub release with the chart attached. A tag with a suffix, such as `v0.2.0-rc.1`, makes a pre-release. The chart and the image always carry the same version; the version in `Chart.yaml` is only what a checkout installs.

Publishing is safe to repeat. If a job of the release fails for a reason that is not in the code, such as the registry refusing a push, re-run the failed jobs of that run: nothing needs a new tag.

## What it does not do

It has no authentication, keeps no history of what changed, cannot be installed for a single namespace, and its images are not signed.

## Licence

[Apache License 2.0](LICENSE).
