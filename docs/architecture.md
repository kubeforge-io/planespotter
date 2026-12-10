# Architecture

Planespotter is one Go binary with the UI embedded. It keeps a small record of every Crossplane resource in memory, kept current by watches, and answers every page from that. There is no database and nothing to back up: the Kubernetes API is the source of truth, and a restart reads it again.

```
 API server ──list+watch per kind──▶ ingest ──▶ index (in memory) ──▶ HTTP API ──▶ UI
      ▲                                                                  │
      └────────── GET one object, on request: YAML, events, pipeline ────┘
```

## Finding what to watch

One watch on CustomResourceDefinitions says which kinds exist. A kind is followed when Crossplane marks it (the `managed`, `composite` or `claim` category; `provider` or `providerconfig` for a provider's configs, since providers do not agree on which) or when it lives under `crossplane.io`. Kinds a composite composes that are not Crossplane's, such as a ConfigMap, are followed only once a composite references them. Two things are skipped on purpose: `ProviderConfigUsage`, which repeats what the managed resource says, and the input schemas functions install as CRDs, which are never objects.

Kinds come and go while it runs: installing a provider starts its watches, removing one stops them.

## Reading the cluster

Each kind gets one list-and-watch at its storage version, never a request per object. The first read is a streaming list where the API server supports it, and pages of 500 where it does not. Four kinds sync at a time, under a client-side rate limit (`qps`, 50 by default), so a start does not hammer the API server.

## What is kept

The decoder reads each object into a small fixed record: identity, conditions, labels, owner and composition references, and a few fields of Crossplane's own kinds. Everything else, `spec.forProvider` and `status.atProvider` included, is skipped while parsing and never allocated. Strings that repeat across objects are stored once.

That is where the memory rule comes from: about 150Mi plus 2Ki per resource.

## Answering

Every object has a slot number, and for every value that can be filtered on (`kind=Bucket`, `ns=team-a`, `state=unhealthy`) there is a bitmap of the slots that have it.

- A filter is a few ANDs and ORs over bitmaps.
- A total, a sidebar count or a "not ready" number is a bit count; no object is looked at.
- Only names, labels and free text look at objects, and only at those the bitmaps left.
- Rows are read from an ordered index from a cursor, so a late page costs what the first does. That index is in order of namespace and name. Any other order sorts what the filter matches for each page: 50 to 100 ms for 100,000 unfiltered rows, less for fewer.

Health, categories and the relations between objects are derived in one place on the server (`internal/semantics`, `internal/api/related.go`), following the conditions each Crossplane kind writes.

## Staying current

The watches keep the index current. Every change raises a revision number, and each browser tab holds one event stream that reports it, at most every two seconds. The stream carries no data: a page asks again for what it shows. That bounds what one open tab can cost, whatever the churn.

`/metrics` is answered from the same index: one pass over the records, kept until the revision number moves, so scraping a quiet cluster costs nothing. It reports counts by kind and by namespace as two families, because as labels of one they would multiply.

What would be expensive to keep is fetched when asked for: an object's YAML, its events and a pipeline's inputs are read from the API server for that one object.

## Replicas

One replica needs nothing. With several, they agree through a Lease which of them watches the cluster; the others forward requests to it. More replicas add availability, not capacity.

## Read-only, by construction

- The one client that reaches the API server has no method that sends anything but GET, and refuses any path to a Secret before a request is made.
- The HTTP API answers anything but GET and HEAD with 405, before routing.
- The chart grants `get`, `list` and `watch`, with the verbs fixed in the template.
- A lint in CI fails the build if product code could write to a cluster.

The one write is the Lease, and only with two or more replicas.

## Why it is built this way

Before any of this was written, the alternatives were measured at 50,000 objects: informers that cache whole objects against a client that decodes only what is kept, an embedded SQLite against in-memory bitmaps, and several graph layout engines. The numbers are in [benchmarks](benchmarks/README.md). In short:

| Choice | Measured |
| --- | --- |
| Decode only what is kept | 116 MiB peak for the first sync of 50,000 objects, against 4.4 to 6.5 GiB with informers caching whole objects |
| Keep a projection, not the object | 0.7 KiB of heap per managed resource, against 77 KiB as a generic map |
| Filter in memory, not in a store | 1 ms at the 95th percentile, against 190 ms in SQLite |
| Streaming list | 19 s to first sync 50,000 objects from a warm API server |

They stop at 50,000 objects, and they are measurements of the approach, not of a release.
