# ADR-0011: Replicas and HA

Status: accepted. Revised after M0 review: the first version had followers replicate the leader's index over a stream, on a StatefulSet.

## Must hold

Two or more replicas are possible without multiplying API server load.

## Decision

**One leader on a Deployment, elected with a Lease. The other replicas forward requests to it.**

```mermaid
flowchart LR
  API[API server] -- "watch, one stream per kind" --> L[Leader pod]
  S[Standby pod] -. "Lease names the leader's address" .- L
  B[Browsers] -- "GET" --> SVC[Service] --> L & S
  S -- "forwards GET" --> L
```

- **Leader:** holds the Lease, runs the watches, holds the index and answers.
- **Standby:** holds no watches and no index. It reads the leader's pod address from the Lease's holder identity and forwards every GET there. It is Ready as soon as it knows the leader.
- **Failover:** the standby takes the Lease and syncs. While it syncs it answers with what it has, and the UI shows the progress. Measured with two processes at 5,000 objects: ready again 2.4 s after a graceful stop, which releases the Lease at once, and 17 s after a hard kill, which waits out the 15 s Lease.
- **No replication.** A standby holds no state. The only traffic between pods is forwarded requests.
- **A replica that loses the Lease exits** and starts again with an empty index, instead of repairing a stale one.

Chart defaults: `replicaCount: 1`, no election, no Lease. With `replicaCount: 2` or more the chart adds the Lease Role, enables election and adds a PodDisruptionBudget.

### Why standbys are Ready

The first revision of this ADR kept standbys not Ready, so the Service would route to the leader only. That does not work on a Deployment. A rolling update waits for new pods to become Ready before it removes old ones, and a new pod could only become Ready by taking the Lease from an old pod that the update was waiting to remove. Forwarding lets every pod be Ready, so updates roll normally and the handover costs one sync during which the UI stays reachable.

## API server load

| Replicas | Watches held | Syncs |
| --- | --- | --- |
| 1 | one per kind | one at start |
| N | one per kind, on the leader only | one at start, one per failover |

## Why not the alternatives

- **Independent replicas, each with its own watches:** load on the API server grows with the replica count.
- **Followers replicating the leader's index** (the first decision): serves current data during failover, but needs stable pod names and a replication protocol. That is a lot of machinery to save about 20 s of sync on a rare event.
- **A shared database:** see [ADR-0004](0004-no-bundled-store.md).

## Consequences

- **Replicas add availability, not read capacity.** One pod answers all readers. Reads are sub-millisecond in memory, so this is not the limit at the expected number of users.
- **Pods must reach each other** on the serving port. A NetworkPolicy that isolates the namespace has to allow that.
- **Forwarded requests are GET only**, are marked, and are never forwarded twice.
- **Leader election needs a write.** See [ADR-0013](0013-read-only-guarantee.md).
- **In-memory history is lost on failover** ([ADR-0005](0005-history.md)).
- **With one replica** the pod is Ready once its first sync is complete, so a rolling update has no gap at all.
