# ADR-0001: Watch scope

Status: proposed, awaiting M0 review

## Must hold

Every Crossplane kind, provider managed resource and arbitrary composed kind is observed. Kinds follow CRDs as they appear and disappear, and inactive ManagedResourceDefinitions cost nothing. Unrelated objects, such as every Deployment in the cluster, are never cached.

## Decision

**CRDs drive the watch set.** Planespotter watches CustomResourceDefinitions and derives what else to watch from them and from the references it sees.

| Source | Rule | Watch |
| --- | --- | --- |
| Crossplane's own APIs | CRD group is `apiextensions.crossplane.io`, `pkg.crossplane.io`, `ops.crossplane.io` or `protection.crossplane.io` | All objects |
| Managed resources | CRD has category `managed` | All objects |
| Composites and claims | CRD has category `composite` or `claim` | All objects |
| Provider configs | CRD has category `provider` | All objects |
| Composed kinds that are none of the above | A composite's `resourceRefs` names the kind | Only objects labelled `crossplane.io/composite` |
| Events | Fixed | All Events, kept only if they are about an indexed object |
| Secrets | Never | Hard block; a composed Secret is a ref-only node |

Rules for the watch set:

- **A CRD appears:** once it is Established, its kind is checked for access ([ADR-0013](0013-read-only-guarantee.md)) and a watch starts.
- **A CRD disappears:** its watch stops and its projections are dropped.
- **An inactive ManagedResourceDefinition** has no CRD, so there is nothing to watch. The MRD itself is an object of a Crossplane kind and is indexed like any other.
- **A composed kind is first referenced:** a label-selected watch starts for it. It stops when no composite has referenced the kind for 10 minutes.
- **Version:** each kind is watched at its storage version, so the API server never runs a conversion webhook on Planespotter's behalf.
- **A kind that cannot be read** stays in the catalog as "unobservable (RBAC)" and shows on the Gaps page.

The CRD watch itself decodes only names, scope, categories, versions and conditions. Real upjet CRDs carry 50–500 KB of OpenAPI schema each, and caching 300 of them whole would cost more memory than every projection combined. The schema browser fetches one CRD on demand, like the detail view.

## Measured

Against 316 kinds with no objects (results in `measurements/ingest-idle-*.json`):

| | Paged LIST | Streaming list |
| --- | --- | --- |
| Time to all watches open | 1,396 ms | 92 ms |
| Requests | 316 LIST, 316 WATCH | 316 WATCH |
| Live heap | 3.7 MiB | 4.6 MiB |
| Goroutines | 636 | 637 |

An idle watch costs under 15 KB of heap and two goroutines. Watching every kind a large provider registers is not a memory concern. The 1.4 s in the paged column is the API server touching each new CRD's storage for the first time; later runs took about 0.1 s either way.

The label selector does its job: with 2,000 unlabelled ConfigMaps beside 1,209 labelled ones, the index held exactly the 50,025 generated objects in every run.

## Namespace allowlist

When `scope.namespaces` is set, namespaced kinds are watched once per listed namespace, and RBAC for them moves from a ClusterRoleBinding to RoleBindings. Cluster-scoped kinds are still watched cluster-wide. The watch count becomes kinds × namespaces, which is fine for a handful of namespaces and wrong for hundreds. The chart documents that limit and the schema caps the list at 50.

## Assumptions to verify in M1

- **ProviderConfig categories.** Selection by the `provider` category is from memory of crossplane-runtime and was not checked against current provider CRDs. If it does not hold, ProviderConfigs are selected by kind name suffix.
- **The composite label on composed resources.** Crossplane's composite controller on `main` still adds `crossplane.io/composite` to what it composes (checked in `internal/controller/apiextensions/composite/api.go`). The golden fixtures must confirm it for resources composed by functions in v2.

## Not measured

Event volume. The harness has no controllers and therefore no Events. One cluster-wide Event watch with a slim decode is cheap per event, but a cluster can produce thousands per minute. M1 measures it on a real cluster and decides whether to filter server-side by `type=Warning`.
