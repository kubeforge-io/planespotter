# ADR-0002: API server load

Status: proposed, awaiting M0 review

## Must hold

One LIST per kind at startup, then watches only. No timed relists, backoff on 429, configurable QPS. Large providers register hundreds of kinds.

## Options

1. **client-go informers.** The standard machinery, caching whole objects.
2. **client-go informers with a transform** that strips the provider payload after decode.
3. **client-go reflectors feeding a store that projects**, so no object is retained.
4. **A small list-and-watch client of our own ("slim")** that decodes the JSON stream straight into the projection and never builds the full object.

Each was run against the same 50,025 objects (mean 20 KB, 894 MiB of JSON in total), syncing 16 kinds at a time, against a warm API server. Every run was its own process, so peak memory belongs to that strategy alone.

## Measured

| Strategy | Sync (s) | CPU (s) | Live heap (MiB) | Peak RSS (MiB) | LIST | WATCH |
| --- | --- | --- | --- | --- | --- | --- |
| 1. Informers, whole objects, LIST | 43.1 | 97.9 | 3,486 | 6,466 | 316 | 316 |
| 1. Informers, whole objects, streaming list | 53.1 | 92.8 | 3,496 | 4,362 | 0 | 316 |
| 2. Informers, stripped after decode, LIST | 37.6 | 85.6 | 301 | 2,769 | 316 | 316 |
| 2. Informers, stripped after decode, streaming list | 41.6 | 88.8 | 311 | 851 | 0 | 316 |
| 3. Reflectors, projecting store, LIST | 52.5 | 76.1 | 44 | 2,562 | 316 | 316 |
| 3. Reflectors, projecting store, streaming list | 38.8 | 77.4 | 55 | 2,067 | 0 | 316 |
| 4. Slim client, LIST | 21.0 | 19.8 | 43 | 353 | 378 | 315 |
| 4. Slim client, streaming list | 19.0 | 14.5 | 49 | 116 | 0 | 316 |

The one row with 315 watches was read a moment before its last watch opened. Three things stand out:

- **Decoding into generic maps is the cost.** Options 1 to 3 all decode every object into `map[string]any` first. That is four to six times the CPU of option 4 and a transient of 0.9 to 6.5 GiB, whatever is kept afterwards.
- **A streaming list helps unevenly.** It brings option 4 down to 116 MiB. Option 2 drops to 851 MiB, still over the limit. Option 3 stays near 2 GiB, because client-go's reflector buffers the streamed objects until the list is complete.
- **Only option 4 fits a 512 MiB pod.** Options 1 to 3 would be OOM-killed during the first sync.

## Decision

**Option 4: a slim list-and-watch client.**

- **Initial sync, preferred:** a streaming list (`watch=true&sendInitialEvents=true&resourceVersionMatch=NotOlderThan`). One request per kind delivers the current state and then becomes the watch. No LIST is issued at all.
- **Initial sync, fallback:** where the API server does not support streaming lists, a paged LIST (`limit=500`, no `resourceVersion`) followed by a WATCH from the list's version. A kind with more than 500 objects takes several requests, each bounded in size. This reads "one LIST per kind" as one pass over each kind, not one HTTP request.
- **Steady state:** watches with bookmarks. There is no resync timer.
- **Reconnect:** a dropped watch resumes from the last seen `resourceVersion`. A `410 Gone`, or a streaming list that broke before its end marker, restarts that kind's sync and nothing else.
- **429:** the client waits for the server's `Retry-After`, with jitter, and tries again.
- **Concurrency:** at most 4 kinds sync at once by default (`ingest.syncConcurrency`). The table below is why.
- **Rate limit:** a client-side token bucket over all non-watch requests, 50 QPS with a burst of 100 by default (`ingest.qps`, `ingest.burst`). The benchmark ran unthrottled.
- **One ingester:** only the leader holds watches ([ADR-0011](0011-replicas-and-ha.md)).

### Sync concurrency

Paged LIST, the fallback path, where concurrency drives the transient:

| Kinds syncing at once (paged LIST) | Sync (s) | CPU (s) | Peak RSS (MiB) |
| --- | --- | --- | --- |
| 1 kind at a time | 51.2 | 26.2 | 155 |
| 4 | 23.0 | 21.6 | 199 |
| 16 (default) | 21.0 | 19.8 | 353 |
| 16, GOMEMLIMIT=256MiB | 26.2 | 22.3 | 280 |

Going from 4 to 16 saves two seconds and costs 150 MiB of peak memory, so the default is 4. The comparison above ran every strategy at 16.

## Cold start

| First sync of 50k objects | Time (s) | 429 responses | Read (MiB) |
| --- | --- | --- | --- |
| Paged LIST, cold API server | 76.7 | 15 | 894 |
| Streaming list, cold API server | 71.9 | 545 | 896 |
| Paged LIST, warm API server | 21.0 | 0 | 894 |
| Streaming list, warm API server | 19.0 | 0 | 896 |

The "cold API server" rows are the first sync after the API server itself restarted, when it has to fill its own cache from etcd before it can answer. It answered 545 requests with 429 in the streaming run and 15 in the paged run, and the client waited them out. That time is the API server's, and no client design shortens it. In a running cluster the cache is warm, because the providers' own controllers watch the same kinds.

The warm figures above are with the API server's GC target lowered to fit the machine. At its default, the same streaming sync took 16–17 s (`measurements/ingest-churn-*.json`).

**Against the 60 s budget:** met with a wide margin when the API server is warm, and missed or borderline when Planespotter starts at the same moment as a cold API server. The design doc proposes stating the budget against a warm API server.

## Consequences

- **We own a reflector.** It is about 150 lines in the prototype, but watch semantics are subtle: bookmarks, `410 Gone`, version ordering, partial streams. It gets its own test suite against envtest, including API server restarts mid-sync, and fuzzing on the stream decoder. The prototype already had one such bug, resuming a broken streaming list instead of restarting it, which the benchmark exposed.
- **JSON only.** Custom resources are not served as protobuf. If CBOR for custom resources becomes generally available, the slim decoder gains a second codec.
- **The typed decode ignores unknown fields.** A field the projection needs must be added to the slim struct. That is the single place the ingest path knows about Crossplane's shapes, and it sits in the semantics package.
- **API server memory is the real ceiling.** The API server itself held 8.0 GiB after serving these 50k objects once. Planespotter adds one watcher per kind to that, which is small beside the cache the providers already require.
