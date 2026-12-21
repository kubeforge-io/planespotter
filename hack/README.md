# hack: load generator and benchmark harness

Everything here exists to measure design decisions or to check the product. None of it ships in the product, and it is a separate Go module so that the product module never depends on code that writes to a cluster.

| Path | What it is |
| --- | --- |
| `loadgen/` | Fills a cluster with Crossplane-shaped objects and churns their conditions. |
| `internal/stub/` | The stub provider: CRDs only, no controller. |
| `internal/project/` | Prototype of the per-object projection, used to measure what it costs. |
| `bench/` | One subcommand per experiment, plus `run.sh` to run them all. |
| `bench/layout/` | Node script that times graph layout engines. |
| `lint-readonly.sh` | Fails if product code could write to the cluster. Part of `make test`, which also vets and tests this module. |
| `chart-test.sh` | Checks what the chart's RBAC renders. Part of `make chart-test`. |
| `smoke.sh` | Checks an installed Planespotter. CI and the release workflow run it against kind. |

## Quick start

```sh
cd hack
go build -o bin/ ./loadgen ./bench

# A throwaway API server and etcd. No Docker, no nodes, no Crossplane.
export KUBEBUILDER_ASSETS="$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@latest use 1.36.2 -p path)"
bin/bench cluster --kubeconfig-out bench.kubeconfig &
export KUBECONFIG=$PWD/bench.kubeconfig

bin/loadgen install                      # 315 CRDs
bin/loadgen generate --objects 5000      # about 30 s
bin/loadgen churn --duration 5m          # 1% of leaves per minute
```

`loadgen` works against any cluster your kubeconfig can write to, including kind. It only needs permission to create CRDs, namespaces, ConfigMaps and the stub kinds.

## What loadgen creates

The stub provider registers 300 managed resource kinds under `*.stub.planespotter.dev`, half cluster-scoped and half namespaced in `.m.` groups, as Crossplane v2 providers do. Sixty of them get objects and the rest stay empty, so the cost of watching idle kinds is part of every measurement. CRDs carry the `managed`, `composite` and `claim` categories that real Crossplane CRDs carry.

`generate` plans composite trees until it reaches the target object count:

- **Fan-out:** each composite has 8 to 40 composed resources.
- **v2 composites:** namespaced, with `spec.crossplane.resourceRefs`.
- **v1 composites:** 20% are cluster-scoped with `spec.resourceRefs`, a `spec.claimRef` and a claim.
- **Nesting:** 3% of roots are composites of composites, and two trees have 2,001 nodes each, the size the tree-view budget is stated for.
- **Other kinds:** 3% of composed resources are ConfigMaps labelled `crossplane.io/composite`, and 2,000 unlabelled ConfigMaps exist that Planespotter must not cache.
- **Size:** managed resources serialize to 10–50 KB (mean about 20 KB), with `spec.forProvider`, `status.atProvider` and server-written `managedFields`.
- **Health:** 60% of composites are healthy. The rest carry correlated failures of one error class, giving roughly 70% Ready, 20% `Synced=False` and 10% `Ready=False` overall. Error messages contain UUIDs, ARNs and timestamps.

`generate` writes an index file that `churn` reads. `churn` flips leaf conditions at a fixed rate and stamps each write, so an ingester can report write-to-index latency.

The same seed gives the same plan. Names are deterministic; UIDs and timestamps are not.

## Running the measurements

```sh
OBJECTS=50000 WORK=/var/tmp/planespotter-bench hack/bench/run.sh
```

This takes about 30 minutes and needs roughly 13 GiB of free memory, almost all of it for the API server. It leaves one JSON file per experiment in `$WORK/results`. The tables are committed as [docs/benchmarks/RESULTS.md](../docs/benchmarks/RESULTS.md).

| Experiment | Question it answers |
| --- | --- |
| `bench bytes` | What does one object cost as JSON and on the Go heap: whole, stripped, projected? |
| `bench ingest` | For each ingestion strategy: time to sync, live heap, peak memory, CPU, API requests. |
| `bench ingest --latency` | How long from a write to the change being in the index, under churn? |
| `bench graph` | Health rollup and subtree reads: adjacency lists in memory against SQLite recursive queries. |
| `bench query` | Filtered, faceted, paginated lists: bitmap indexes in memory against indexed SQLite tables. |
| `bench store` | Snapshot and condition-history costs in SQLite. |
| `bench ssar` | Cost of one SelfSubjectAccessReview per kind at startup. |
| `bench/layout` | Layout time for a 2,001-node tree in ELK, dagre and a tidy-tree algorithm. |

## Limits of the harness

- **No controllers.** Nothing reconciles, so composite conditions do not follow their children during churn, and there are no Kubernetes Events.
- **No real Crossplane kinds.** Compositions, packages, Operations and Usages are not generated yet. They are few in number and do not move the scale results, but they are missing as fixtures.
- **One machine.** The API server, etcd, loadgen and the ingester share its cores. Latency under churn includes that contention.
- **Synthetic payloads.** Field names and sizes follow upjet resources, but values are random strings, which compress and intern worse than real ones.
