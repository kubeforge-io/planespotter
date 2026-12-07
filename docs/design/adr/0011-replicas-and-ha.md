# ADR-0011: Replicas and HA

Status: accepted. Revised after M0 review: the first version had followers replicate the leader's index over a stream, on a StatefulSet.

## Must hold

Two or more replicas are possible without multiplying API server load.

## Decision

**Active/passive on a Deployment, elected with a Lease.**

```mermaid
flowchart LR
  API[API server] -- "watch, one stream per kind" --> L[Leader pod: Ready]
  S[Standby pod: not Ready] -. "Lease" .- L
  B[Browsers] -- "GET" --> SVC[Service] --> L
```

- **Leader:** holds the Lease, runs the watches, holds the index, passes its readiness probe and receives all traffic.
- **Standby:** holds no watches and no index. It is alive and not Ready, so the Service does not route to it.
- **Failover:** the Lease expires after 15 s, the standby takes it, syncs once and becomes Ready. At 50k objects that is about 35 to 40 s in total against a warm API server.
- **No replication stream.** Pods never talk to each other. There is no internal port, no headless Service and no pod identity.

Chart defaults: `replicaCount: 1`, no election, no Lease. With `replicaCount: 2` or more the chart adds the Lease Role and enables election.

## API server load

| Replicas | Watches held | Syncs |
| --- | --- | --- |
| 1 | one per kind | one at start |
| N | one per kind, on the leader only | one at start, one per failover |

## Why not the alternatives

- **Independent replicas, each with its own watches:** load on the API server grows with the replica count.
- **Followers replicating the leader's index** (the first decision): serves reads during failover, but needs stable pod names, an internal protocol and a NetworkPolicy. That is a lot of machinery to save about 20 s of sync on a rare event.
- **A shared database:** see [ADR-0004](0004-no-bundled-store.md).

## Consequences

- **Replicas add availability, not read capacity.** One pod serves all readers. Reads are sub-millisecond in memory, so this is not the limit at the expected number of users.
- **Failover has a gap** of one Lease expiry plus one sync, during which the UI is unavailable. A rolling update has the same gap unless the new pod syncs before the old one releases the Lease; the chart sets `maxSurge: 1` and the leader releases the Lease on SIGTERM.
- **Leader election needs a write.** See [ADR-0013](0013-read-only-guarantee.md).
- **In-memory history is lost on failover** ([ADR-0005](0005-history.md)).
