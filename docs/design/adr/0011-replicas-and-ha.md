# ADR-0011: Replicas and HA

Status: proposed, awaiting M0 review

## Must hold

Two or more serving replicas are possible without multiplying API server load.

## Options

1. **Independent replicas.** Each replica runs its own watches. Simple, but API server load grows with the replica count, which the budget rules out.
2. **Leader-elected ingestion, shared store.** One replica ingests into PostgreSQL and all replicas read from it. Needs a database server on the read path.
3. **Leader-elected ingestion, replicated index.** One replica ingests. The others follow its change stream and hold the same index in memory.
4. **Separate ingest and serve workloads, no election.** No Lease, but no ingest failover either.

## Decision

**Option 3.** All replicas are the same workload. One holds the Lease and ingests. The others replicate from it.

```mermaid
flowchart LR
  API[API server] -- "watch, one stream per kind" --> L[Leader replica]
  L -- "snapshot, then numbered batches" --> F1[Follower replica]
  L -- "snapshot, then numbered batches" --> F2[Follower replica]
  B[Browsers] -- "GET, SSE" --> L & F1 & F2
```

- **Workload:** a StatefulSet with a headless Service, so followers can address the leader by a stable name. The Lease's holder identity is the pod name.
- **Replication:** a follower opens one stream to the leader on an internal port. It receives a snapshot of the projections, then the same numbered change batches that browsers receive ([ADR-0008](0008-live-updates.md)). There is one change protocol in the product, used twice.
- **What a follower holds:** the full index, graph and search indexes in memory, so reads never leave the pod. At 50k objects that is about 53 MiB per replica.
- **Failover:** when the leader goes away, its Lease expires after 15 s. A follower takes it and starts its own watches, which is one sync (19–21 s against a warm API server). Until that completes it serves the state it replicated, marked as catching up.
- **Trust on the internal port:** the stream carries exactly what the public API serves. It needs no credentials beyond a NetworkPolicy that admits Planespotter pods only.
- **Store:** each replica writes its own SQLite file from the stream it applies ([ADR-0004](0004-bundled-store.md)). There is no shared volume and no shared database.

Chart defaults: `replicaCount: 1`, no election, no Lease. With `replicaCount: 2` or more the chart adds the Lease Role, enables election and sets the PodDisruptionBudget to `minAvailable: 1`.

## API server load

| Replicas | Watches held | Syncs |
| --- | --- | --- |
| 1 | one per kind | one at start |
| N | one per kind, on the leader only | one at start, one per failover |

Detail-view GETs come from whichever replica serves the click. They scale with users, not replicas.

## Why not the alternatives

- **Shared PostgreSQL** would make a database server part of every read. [ADR-0007](0007-query-and-search.md) measured store-side queries at more than 100 times slower than in-memory ones with SQLite. PostgreSQL would narrow that, but it adds a pod, credentials and an image supply question to gain nothing on the read path.
- **Separate workloads without election** was the first proposal. It avoids the Lease, but an ingester restart leaves every reader stale until it is back. The project owner preferred ingest failover and accepted the Lease ([ADR-0013](0013-read-only-guarantee.md)).

## Consequences

- **Leader election needs a write.** See [ADR-0013](0013-read-only-guarantee.md).
- **History can differ across replicas.** A replica that joins late has transitions only from when it joined. On join it copies the leader's history once, which closes most of the gap. The UI does not promise identical history across replicas.
- **Sequence numbers are scoped to a leader term.** A browser that reconnects to a replica following a different term gets a resync, not a replay.
- **A network partition between replicas** leaves a follower serving stale data. It knows, because the stream is down, and it says so in the UI and on `/readyz`.

## Not measured

The replication stream is not built yet, so its cost is inferred: a snapshot is the 24 MiB gob encoding measured in [ADR-0004](0004-bundled-store.md), and the steady stream is the browser protocol. M1 measures failover time end to end.
