# ADR-0003: Memory and caching

Status: proposed, awaiting M0 review

## Must hold

The scale budgets are met at 50k objects: under 512 MiB per app pod. Full upjet managed resources run 10–50 KB each, so caching whole objects in memory is not an option.

## Measured: bytes per object

Sampled from the benchmark cluster (`measurements/bytes.json`):

| Bytes per object | Mean | p50 | p95 | Max |
| --- | --- | --- | --- | --- |
| Managed resources: JSON, whole | 19,888 | 17,986 | 35,279 | 52,177 |
| JSON, without managedFields | 15,565 | 13,957 | 28,118 | 40,940 |
| JSON, without managedFields, forProvider, atProvider | 1,193 | 1,135 | 1,552 | 1,613 |
| Go heap, whole, as generic maps | 77,038 |  |  |  |
| Go heap, stripped, as generic maps | 5,556 |  |  |  |
| Go heap, projection | 744 |  |  |  |
| Composites and claims: JSON, whole | 4,720 | 4,745 | 7,577 | 8,223 |
| JSON, without managedFields | 3,863 | 3,876 | 6,645 | 7,326 |
| JSON, without managedFields, forProvider, atProvider | 3,863 | 3,876 | 6,645 | 7,326 |
| Go heap, whole, as generic maps | 23,238 |  |  |  |
| Go heap, stripped, as generic maps | 16,973 |  |  |  |
| Go heap, projection | 2,462 |  |  |  |

Two readings matter:

- **A decoded object is about four times its JSON size.** A 20 KB managed resource held as `map[string]any` takes 77 KB of heap. Fifty thousand of them are 3.4 GiB, measured, not estimated.
- **Stripping after decode is not enough.** Removing `managedFields`, `spec.forProvider` and `status.atProvider` from the generic map still leaves 5.6 KB per managed resource, because maps of maps are expensive however little they hold.

## Decision

**An in-memory projection, and nothing else in memory.** Each object is reduced at decode time to a fixed-shape record. Full objects are never held; the detail view fetches them on demand ([ADR-0009](0009-detail-view.md)).

The projection holds:

| Group | Fields |
| --- | --- |
| Identity | UID, API version, kind, namespace, name, resource version, generation, creation time |
| Health | Each condition's type, status, reason, message and last transition; observed generation |
| Relations | Composed resource refs (v1 and v2 shapes), claim ref, controlling owner UID, ProviderConfig ref, composition and revision |
| Lifecycle | Deletion timestamp, finalizer names, paused, management policies |
| Search | All labels; external name |

It does not hold `spec.forProvider`, `status.atProvider`, `managedFields`, or any annotation outside a fixed allowlist. `kubectl.kubernetes.io/last-applied-configuration` in particular is never kept, because it is a copy of the object and can carry sensitive values.

Repeated strings (kinds, namespaces, label keys and values, condition reasons) are interned.

The benchmark's prototype projection holds a subset of this table: the Ready and Synced conditions only, a finalizer count instead of names, and no management policies. The full projection will be somewhat larger per object. The fields it adds are short and mostly interned, and M1 re-measures with the real record.

### What it costs at 50k objects

| Component | Live heap |
| --- | --- |
| Projections | 49 MiB (1,024 bytes per object) |
| Graph: adjacency and counters | 3.2 MiB |
| Search: bitmap indexes and sort order | 1.4 MiB |
| **Total measured** | **about 53 MiB** |

Peak resident memory during the first sync was 116 MiB with a streaming list and 353 MiB with paged LIST at 16 kinds in parallel. With `GOMEMLIMIT=256MiB` the paged sync peaked at 280 MiB and took 26 s.

Not yet in that total: the Event ring buffer (20 per object, bounded), the detail-view cache (up to 13 MiB) and per-connection SSE state. None of them grows with object size.

**Against the budget:** about a tenth of 512 MiB is live data at 50k objects. The 100k stretch target doubles the projection and stays far inside the limit.

## Chart defaults that follow

- `resources.requests.memory: 128Mi`, `resources.limits.memory: 512Mi`.
- `GOMEMLIMIT` is set from the memory limit (80%), so the Go runtime collects harder as it nears the limit instead of being killed.
- The paged-LIST fallback uses a page size of 500 and a sync concurrency of 4 ([ADR-0002](0002-api-server-load.md)). Their product bounds the transient: 199 MiB peak at 4, against 353 MiB at 16.

## Consequences

- **The projection is the contract.** A view that needs a field the projection lacks either adds it there, for every object, or reads it from a live GET. Views that list thousands of rows may only use projected fields.
- **Condition messages are the largest variable part.** A failing managed resource carries a 200–500 byte error message. If a provider writes multi-kilobyte messages, the projection truncates them at 2 KB and the detail view shows the rest.
- **`status.atProvider` is not searchable.** Search covers projected fields only.
