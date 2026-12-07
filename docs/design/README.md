# Planespotter design (M0)

Status: proposed, awaiting review · 2026-12-07

This is the M0 deliverable from the project handoff: one decision record per concern, each backed by measurements from `hack/bench` at the design point of 50,000 objects. No product code exists yet. M1 starts when this is reviewed.

## Decisions at a glance

| # | Concern | Decision | Evidence |
| --- | --- | --- | --- |
| [0001](adr/0001-watch-scope.md) | Watch scope | CRDs drive the watch set, selected by Crossplane group and category. Composed non-Crossplane kinds are watched by label, on first reference. | 316 kinds idle: 4.6 MiB |
| [0002](adr/0002-api-server-load.md) | API server load | Our own slim list-and-watch client. Streaming list where supported, paged LIST otherwise, then watches. | 15 s CPU against 98 s for client-go informers |
| [0003](adr/0003-memory-and-caching.md) | Memory and caching | In-memory projection only. Full objects are never cached. | 49 MiB against 3,486 MiB for whole objects |
| [0004](adr/0004-no-bundled-store.md) | No bundled store | Plain Deployment, index in memory, nothing on disk. PostgreSQL only as a possible later history backend, never as a cache. | Sync 16–21 s at 50k |
| [0005](adr/0005-history.md) | History | Condition transitions and Warning events, messages normalized. In memory for now; a durable backend is deferred. | 142 bytes per row |
| [0006](adr/0006-graph-model-and-health.md) | Graph and health | Adjacency lists in memory with unhealthy-descendant counters. | Rollup update 0.03 µs against 157 µs in SQLite |
| [0007](adr/0007-query-and-search.md) | Query and search | Roaring bitmap per field value, in memory. | p95 0.9 ms against 190 ms in SQLite |
| [0008](adr/0008-live-updates.md) | Live updates | Server-Sent Events, numbered batches on a 250 ms tick, resync on reconnect. | Write-to-index p99 487 ms |
| [0009](adr/0009-detail-view.md) | Detail view | Live GET, cached by UID and resource version. Secret block and redaction in the client wrapper. | Not benchmarked |
| [0010](adr/0010-graph-rendering.md) | Graph rendering | Graph rooted at one composite; no whole-cluster map. Tree table by default, tidy-tree layout, large trees behind a warning. | Layout 2.2 ms against 1,209 ms |
| [0011](adr/0011-replicas-and-ha.md) | Replicas and HA | Deployment with a Lease. Only the leader watches; standbys forward to it and take over after one sync. | Failover 2.4 s graceful, 17 s hard, at 5k objects |
| [0012](adr/0012-local-mode.md) | Local mode | Same binary, `planespotter local`, loopback only, CGO-free. | Not benchmarked |
| [0013](adr/0013-read-only-guarantee.md) | Read-only guarantee | Two documented write calls: SelfSubjectAccessReview and one Lease. | SSAR 1.2 ms each |

The pattern across the table: **everything on a read path is in memory, and the store is for history and warm restart only.** At 50k objects the whole in-memory model is about 53 MiB, so there is no memory pressure pushing data into a store, and every store-side alternative measured 8 to 5,000 times slower.

## Architecture

```mermaid
flowchart TB
  subgraph cluster[Kubernetes cluster]
    API[API server]
    subgraph release[Helm release: one Deployment]
      subgraph leader[Leader pod, Ready]
        ACC[access check]
        ING[slim ingester]
        SEM[semantics: projection, refs, health, normalizer]
        IDX[index, graph, search, history ring]
        HTTP[HTTP: REST, SSE, embedded UI]
        ING --> SEM --> IDX --> HTTP
      end
      SB[Standby pod: no watches, no index, forwards to the leader]
      SVC[Service]
    end
  end
  API -- "watch per kind" --> ING
  ACC -- "SelfSubjectAccessReview" --> API
  HTTP -. "GET one object, on click" .-> API
  SB -. "Lease" .- leader
  SVC --> HTTP & SB
  SB -- "forwards GET" --> HTTP
  U[Browser] -- "GET, SSE" --> SVC
```

One binary, one workload. Data moves in one direction:

1. **Discovery** watches CRDs and decides which kinds to watch.
2. **The ingester** opens one stream per kind and decodes each object straight into a projection of about 1 KB.
3. **Semantics** is the only package that knows Crossplane: ref shapes, health rules per kind, message normalization. Everything downstream works on projections and node states.
4. **The index** holds projections, the composition graph with health counters, and bitmap search indexes.
5. **HTTP** serves lists, trees, search and an SSE stream of changes from the index, and fetches a full object from the API server only when a user opens one.
6. **Nothing is written to disk.** A restarted pod rebuilds from the API server in one sync ([ADR-0004](adr/0004-no-bundled-store.md)).
7. **A standby pod**, when there is one, forwards requests to the leader and syncs when it wins the Lease ([ADR-0011](adr/0011-replicas-and-ha.md)).

### API sketch

All routes are GET. This is a sketch for orientation; M1 writes the OpenAPI document.

| Route | Returns |
| --- | --- |
| `/api/v1/objects?q=…&cursor=…` | A page of projections, the total and facet counts |
| `/api/v1/objects/{uid}` | One projection with its node state and failure path |
| `/api/v1/objects/{uid}/tree?collapse=12` | The subtree, optionally with siblings collapsed |
| `/api/v1/objects/{uid}/yaml` | The full object, fetched live and redacted |
| `/api/v1/objects/{uid}/history` | Condition transitions and Warning events |
| `/api/v1/errors` | Error clusters with counts |
| `/api/v1/kinds`, `/api/v1/gaps` | The kind catalog; kinds that cannot be read |
| `/api/v1/stream?view=…` | SSE: numbered change batches for the named views |
| `/healthz`, `/readyz`, `/metrics` | Liveness, index state, Prometheus metrics |

### Repository layout for M1

```
cmd/planespotter/          serve, local, version
internal/kube/             read-only client wrapper: Get, List, Watch
internal/kube/access/      SelfSubjectAccessReview (lint-allowlisted)
internal/kube/election/    Lease leader election (lint-allowlisted)
internal/ingest/           discovery, slim list-and-watch client
internal/semantics/        projection, refs, health rules, normalizer
internal/index/            projections, bitmaps, sort order
internal/graph/            adjacency, rollup, tree reads
internal/query/            filter grammar
internal/api/              router, handlers, SSE
ui/                        React, TypeScript, Vite
charts/planespotter/       the Helm chart
hack/                      loadgen and benchmarks (separate Go module)
```

## Budgets: measured against target

All at 50,025 objects on a 4-core, 15 GiB machine that also ran the API server, etcd and the load generator. Method and raw results are in [measurements](measurements/README.md).

| Budget | Target | Measured | Status |
| --- | --- | --- | --- |
| Memory, app pod | < 512 MiB | 53 MiB live; 116 MiB peak during sync (streaming), 353 MiB (paged) | Met for the data model. HTTP, Events and UI serving not built yet. |
| Memory and disk, store | Stated per option | No store. Memory limit sized as 150 MiB + 2 KB per object. | Stated |
| Cold start from empty | < 60 s | 19–21 s against a warm API server; 72–77 s when the API server itself has just restarted | Met warm. Not met cold; see below. |
| Warm restart with a store | < 10 s to serve last state | No store: a restart is one sync, 16–21 s at 50k | Not met, by decision ([ADR-0004](adr/0004-no-bundled-store.md)) |
| First paint | < 5 s after pod start | Not measurable yet | M1 |
| Query latency | p95 < 100 ms | p95 0.9 ms, p99 1.1 ms | Met |
| Tree view | < 1 s for 2,000 nodes | Server 1.6 ms, layout 2.2 ms; paint not measured | Met for server and layout; paint in M3 |
| Event throughput | 200 events/s, p99 < 2 s to screen | 179 changes/s reached; write-to-index p99 487 ms, write included | Ingest leg met at 179/s. 200/s needs a bigger machine; the browser leg is not built. |
| API server load | One LIST per kind, then watches; constant as replicas grow | Streaming: 0 LIST, 1 WATCH per kind. Paged: 378 LIST requests for 316 kinds, 1 WATCH per kind. Leader only. | Met |

### The cold-start budget needs a qualifier

Syncing 50k objects from an API server that has just restarted took 72–77 s, most of it waiting for the API server to fill its own cache from etcd. No client design changes that. (The API server ran with a lowered GC target in these runs to fit the machine, which slows it; expect somewhat better at its default.) In a running cluster the cache is already warm, because every provider controller watches the same kinds, and the sync took 19–21 s, or 16–17 s with the API server at its default GC target.

**Proposed wording:** "under 60 s to fully indexed against an API server that is already serving the watched kinds". During the wait, Planespotter serves what it has and shows "index incomplete", which the first-paint budget already requires.

### The event-throughput budget was limited by the test machine

The load generator asked for 200 changes per second and the machine delivered 179: four cores were shared by the API server, etcd, the load generator and the ingester, and each change rewrites a 20 KB object on the server. At that rate the ingester used 0.58 ms of CPU per change, 12% of one core, and applied changes to the index in 104 ms at p50 and 487 ms at p99, measured from before the write was sent. At the handoff's own churn of 1% per minute the p99 was 25 ms.

The ingester is not the limit. Showing 200 per second sustained needs a run where the API server has its own cores, which the nightly benchmark in CI should provide.

## Deviations from the handoff

Each is argued in its ADR. They are listed here so the review can accept or reject them in one place.

1. **Two write calls exist.** SelfSubjectAccessReview and a Lease, by the project owner's decision. The guarantee is reworded to "never writes to anything it shows" ([ADR-0013](adr/0013-read-only-guarantee.md)).
2. **No bundled store at all**, embedded or external. The index lives in memory and rebuilds from the API server ([ADR-0004](adr/0004-no-bundled-store.md)).
3. **History is in memory** and does not survive a restart until an optional history backend exists ([ADR-0005](adr/0005-history.md)).
4. **Extra replicas are standbys** that forward to the leader, not readers ([ADR-0011](adr/0011-replicas-and-ha.md)).
5. **"One LIST per kind" is read as one pass per kind.** The paged fallback makes several bounded requests for a large kind. The preferred path makes no LIST at all ([ADR-0002](adr/0002-api-server-load.md)).
6. **client-go informers are not used for ingestion.** They cannot meet the memory budget ([ADR-0002](adr/0002-api-server-load.md)).
7. **ELK and dagre are not used for trees.** They miss the 1 s budget at 2,000 nodes; a tidy-tree layout does not ([ADR-0010](adr/0010-graph-rendering.md)).
8. **No whole-cluster graph.** The drawn graph is rooted at one composite. Trees over 500 nodes open collapsed and load in full behind a warning ([ADR-0010](adr/0010-graph-rendering.md)).
9. **History stores normalized messages**, not exact ones ([ADR-0005](adr/0005-history.md)).

## Corrections to the handoff

Checked against upstream sources on 2026-12-07.

- **Crossplane's current line is v2.5**, released 2026-11-24, not v2.4. The supported releases are v2.3, v2.4 and v2.5, which is the "last three minors" e2e matrix.
- **The CLI has moved.** It lives in `crossplane/cli`, and trace is `crossplane resource trace`, not `crossplane beta trace`. Its output formats are `default`, `wide`, `json`, `dot` and `yaml`.

## Open questions from the handoff

**Do Crossplane's built-in aggregated view roles exclude Secrets?** Yes, on `main`. The `crossplane:aggregate-to-view` ClusterRole grants `get`, `list`, `watch` on Events, Namespaces and Crossplane's own API groups, and nothing on core Secrets. The RBAC manager adds one aggregated view role per provider revision and per XRD, each with read verbs on that provider's or XRD's own kinds. So the chart can bind the ServiceAccount to Crossplane's view role and stop listing provider groups in values. Three caveats:

- It depends on Crossplane's RBAC manager, which is on by default but can be disabled.
- It also grants read on the `secrets.crossplane.io` group. Those are store configurations, not Secret data.
- Composed non-Crossplane kinds still need rules from Helm values.

Proposed chart default: `rbac.crossplaneViewRole: crossplane-view`, with `rbac.extraRules` for everything else. The older releases in the support window need the same check before M5.

**Is `trace -o json` stable enough to be the golden reference?** Not as bytes. The `resource` command group is marked beta, and the command has moved repositories once already. The golden tests record the CLI version beside each fixture and compare a normalized tree: kind, namespace, name, Ready, Synced and children, in sorted order. A CLI upgrade then shows up as a reviewable diff in fixtures, not as a broken build.

**Should 1.1 add read-only Prometheus queries?** Yes, as an optional integration that is off by default. Reconcile rate and workqueue depth answer "is the provider stuck or just slow", which conditions cannot. It needs a Prometheus URL in values and one more NetworkPolicy egress rule, and nothing in this design blocks it.

**Should multi-cluster arrive as a thin federation?** Yes, later, and outside the core. Every route is already scoped to one cluster and every deep link can carry a cluster ID. A federation layer is a separate small service that lists instances and proxies to them.

**Should the default install bundle a store?** No ([ADR-0004](adr/0004-no-bundled-store.md)). The API server is the durable copy, and a Deployment with nothing on disk is the simplest thing to operate. The cost is that history starts empty after a restart.

## Risks

| Risk | Why it matters | Mitigation |
| --- | --- | --- |
| Our own watch client has a correctness bug | A missed event is a wrong answer shown with confidence | Dedicated test suite against envtest with API server restarts and forced `410 Gone`; fuzzed stream decoder; a debug endpoint that diffs the index against a fresh LIST of one kind |
| Synthetic payloads flatter the numbers | Random strings are not real upjet objects | "Record three real clusters" stays on the task list; M1 re-runs `bench bytes` and `bench ingest` on those recordings |
| Event volume is unmeasured | One busy cluster can emit thousands of Events a minute | Measure on a real cluster in M1 before the Events feature is built; fall back to Warnings only |
| The normalizer splits or merges error clusters | Error clusters are a headline feature | Fixture-driven tests from real provider messages; versioned dictionary |
| API server memory | The API server held 8.0 GiB for these 50k objects | Not Planespotter's to fix, but the docs say what one more watcher per kind costs and how to scope with the namespace allowlist |
| Leader failover during an incident | The moment people most need the UI | A standby takes the Lease and syncs: about 35 to 40 s at 50k. Measure end to end once the chart exists |

## What was not measured in M0

- PostgreSQL and Valkey. There was no container runtime in the environment, and the decision does not rest on their speed.
- Anything in a browser: first paint, paint time for large trees, change-to-screen.
- Kubernetes Events, real Crossplane control-plane kinds, real provider payloads.
- Failover between leader and standby.
- Behaviour above 50k objects. The API server would not fit beside the harness on a 15 GiB machine. See the next section.

## The first adopter is already past the stretch target

The handoff sets 50,000 objects as the design point and 100,000 as a stretch. The project owner's production cluster holds well over 100,000 managed and composite resources, so the stretch target is the number that has to work.

Nothing measured suggests it will not. Every in-memory cost is linear in object count, and scaling the 50k figures to 100k gives:

| | 50k, measured | 100k, extrapolated |
| --- | --- | --- |
| Live heap | 53 MiB | about 110 MiB |
| Sync against a warm API server | 16–21 s | 35–45 s |
| Unfiltered query, p95 | 1.1 ms | about 2.5 ms |
| History on disk, 72 h at 1% churn per minute | 586 MiB | about 1.2 GiB, over the default 1 GiB cap |

These are extrapolations, and the sync time is close enough to the 60 s budget to need a real run. **Proposal:** make 150,000 the design point for M1, and run the harness on a machine with 32 GiB or more so the API server fits. The decisions in this document do not change; the chart's default history cap and the CI machine size do.

## Next: M1

Build discovery, the slim ingester, semantics, the index and the read-only client wrapper, installable from the chart, with `bench ingest` pointed at the real binary instead of the prototype. Exit: 50k objects meet the memory and cold-start budgets in CI.

Before M1 starts, the review needs to settle the nine deviations above, the reworded cold-start budget and the design point.
