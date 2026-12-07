# ADR-0004: Bundled store

Status: proposed, awaiting M0 review

## Must hold

The store holds derived data only and rebuilds from the API without loss. Its lifecycle belongs to the chart: generated credentials, automatic schema migrations, optional PVC. It never persists Crossplane Secret data.

## What a store is for

[ADR-0003](0003-memory-and-caching.md), [ADR-0006](0006-graph-model-and-health.md) and [ADR-0007](0007-query-and-search.md) put the index, the graph and search in memory, and measured them at 8 to 5,000 times faster there than in SQLite. That leaves exactly two jobs only a store can do:

- **History:** condition transitions and Warning events kept longer than the API server keeps Events ([ADR-0005](0005-history.md)).
- **Warm restart:** serving the last known state in seconds while watches catch up.

Neither job is on the read path of a list, a tree or a search.

## Options

| Option | Extra pods | Credentials | Fits the jobs | Verdict |
| --- | --- | --- | --- | --- |
| Embedded SQLite | none | none | History needs indexes, range deletes and ad-hoc queries. SQLite has them. | **Chosen** |
| Embedded bbolt | none | none | Fine for a snapshot. History would need hand-built secondary indexes and retention. | Rejected |
| PostgreSQL (subchart or CloudNativePG) | 1–3 | generated, rotated | More than the jobs need. Earns its place only if queries run in the store, and they do not. | Rejected for 1.0 |
| Valkey | 1 | generated | A cache with no durable history. Warm restart alone does not justify a pod. | Rejected |

## Decision

**Embedded SQLite, one file per replica, off the read path.**

- **Driver:** `modernc.org/sqlite`, pure Go. The binary stays static and runs in a distroless image with no C library.
- **Location:** a volume mounted at `/var/lib/planespotter`. By default it is an `emptyDir` with a size limit. With `store.persistence.enabled: true` it is a PVC from the StatefulSet's volume claim template.
- **Contents:** condition transitions, a dictionary of normalized messages, Warning events, a snapshot of the projections and a metadata row with the schema version and the cluster's UID.
- **No Secret data:** only projected fields are written, and the projection has no Secret content to begin with. Redaction rules run before the projection is built.
- **Schema changes:** the binary knows one schema version. If the file's version differs, or the cluster UID does not match, the file is deleted and rebuilt. There are no migrations to write or test.
- **Credentials:** none. There is no network listener and no user. The file is readable only by the pod's UID.
- **Encryption at rest:** whatever the volume gives. An `emptyDir` is on the node's disk; a PVC follows its StorageClass. The chart README says so.

### Chart values

```yaml
store:
  enabled: true          # false: no history beyond memory, no warm restart
  type: sqlite           # the only type in 1.0
  retention: 72h         # history window
  maxSize: 1Gi           # oldest history is dropped first when reached
  persistence:
    enabled: false       # false: emptyDir, gone with the pod
    size: 2Gi
    storageClass: ""
    retainOnUninstall: false
```

**The default install bundles the store on an `emptyDir`.** That answers the handoff's open question. History works out of the box and survives container restarts, the install has no storage prerequisite, and uninstall leaves nothing behind. Persistence is one value away for those who want history to survive a rescheduled pod.

## Measured

At 50,025 objects, with the pure-Go driver, WAL mode and `synchronous=NORMAL` (`measurements/store.json`):

| Snapshot of 50k projections | Write (ms) | Read (ms) | Size (MiB) |
| --- | --- | --- | --- |
| SQLite table, one JSON row per object | 2,465 | 1,105 | 97.7 |
| Single gob file | 162 | 184 | 24.3 |

**Warm restart against the 10 s budget:** reading the snapshot back takes 184 ms. The budget is met with either format. The snapshot is written as a single file beside the database, every 60 s and on shutdown, because that is 6 times faster and a quarter of the size.

**Sizing history:** the handoff's churn of 1% of objects per minute is about 1,000 condition rows per minute at 50k objects, or 195 MiB per day at 142 bytes per row. The default 72 h window is about 586 MiB, inside the 1 GiB cap. Sustained churn at that level is a harness setting, not a typical cluster.

## Deviations from the handoff

- **No external instance in 1.0.** The handoff asks for an option to point at an existing external store. With SQLite off the read path there is nothing an external database would improve, and supporting PostgreSQL means a second schema, a second driver and a second test matrix. The store sits behind a Go interface, so a PostgreSQL implementation can be added later without touching callers.
- **"Generated credentials" has nothing to generate.** An embedded file has no login.

## Not measured

PostgreSQL and Valkey were not benchmarked. The M0 environment had no container runtime, and the decision does not rest on their speed: it rests on the store not being on the read path. If a later requirement puts queries in the store, such as history search across weeks, that is the moment to benchmark PostgreSQL.

## Consequences

- **Each replica has its own history file** ([ADR-0011](0011-replicas-and-ha.md)).
- **Losing the file loses history and nothing else.** The index rebuilds from the API server in the time of one sync.
- **SQLite has one writer.** History writes are batched on the same tick as live updates, about four commits per second. A 200-row commit measured 52 ms at p99.
