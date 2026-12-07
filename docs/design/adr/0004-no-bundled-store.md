# ADR-0004: No bundled store

Status: accepted. Revised after M0 review: the first version chose embedded SQLite on a StatefulSet volume.

## Must hold

- **The Kubernetes API is the only source of truth.** Anything Planespotter holds is derived and rebuilds from it without loss.
- **The workload is a plain Deployment.** No volume, no PVC, no per-pod identity.
- **Planespotter keeps working as long as the API server can enumerate.** There is no object count at which it stops by design.

## Decision

**No store in the default install. Each pod builds its index in memory from the API server and keeps nothing on disk.**

- **Index, graph and search** are in memory ([ADR-0003](0003-memory-and-caching.md), [ADR-0006](0006-graph-model-and-health.md), [ADR-0007](0007-query-and-search.md)). M0 measured them at 8 to 5,000 times faster there than in SQLite.
- **History** is a bounded ring in memory for now ([ADR-0005](0005-history.md)). It starts empty when a pod starts.
- **Restart** costs one sync: 16 to 21 s at 50k objects against a warm API server. Until it completes, the pod is not Ready and the UI says how far the sync is.

## Why not a cache in PostgreSQL

The project owner asked whether a stateless Deployment with a bundled PostgreSQL as its cache is the sounder design. It is not, for three reasons:

- **It moves the state, it does not remove it.** The Deployment becomes stateless and the chart gains a database that needs a volume, credentials, upgrades and backups nobody wants to restore.
- **The durable copy already exists.** etcd, through the API server, holds everything the cache would. A second durable copy can only be stale.
- **Reads get slower.** Every list, tree and search would cross a network to a database instead of reading local memory.

| Option | Extra pods | State to operate | Read path | Verdict |
| --- | --- | --- | --- | --- |
| In memory only | none | none | local memory | **Chosen** |
| Embedded SQLite on a volume | none | a volume per pod, a StatefulSet | local memory; disk for history | Rejected: buys warm restart and durable history at the price of the workload model |
| PostgreSQL as cache | 1 to 3 | database, volume, credentials | network | Rejected |
| PostgreSQL as history backend | 1 to 3, or external | database | local memory; network for history | **Deferred**, optional, off by default |

## Scaling with the cluster

Memory grows linearly with object count: about 1 KB per object, where the API server holds about 160 KB for the same object. A cluster the API server can serve is one Planespotter can index, given a memory limit sized for it.

- **Sizing:** the chart documents `limit ≈ 150 MiB + 2 KB × objects`, which leaves headroom for sync peaks. That is about 256 MiB at 50k objects and 512 MiB at 150k.
- **No silent cliff:** the pod exports its index size against its limit as a metric, and the UI shows a warning above 80%. The failure mode is a visible warning long before an OOM kill.
- **Sort order is an ordered index** (a B-tree), updated in place on each change. Nothing is rebuilt per change or per request.

## Deviations from the handoff

- **No bundled store.** The handoff asks for one with generated credentials and migrations. With nothing on the read path that needs it, the default install has none.
- **History does not survive a restart** until a history backend is configured. The handoff's history requirement is met in memory within a pod's lifetime only.

## Consequences

- **A restart loses history and nothing else.**
- **If durable history is wanted later,** it goes behind an interface with PostgreSQL as the natural backend, external or operator-managed, never in the read path of a list or a tree.
- **The SQLite and snapshot measurements from M0** remain in `measurements/` as the record of why the store came off the read path. They no longer describe a shipped component.
