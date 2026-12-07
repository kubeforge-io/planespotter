# ADR-0009: Detail view

Status: built, with differences listed under "As built"

## Must hold

Full YAML of any indexed object is available. The Secret hard block is enforced in code.

## Options

1. A live GET against the API server, with a short LRU in front.
2. The full object kept in the bundled store.

## Decision

**A live GET with an exact cache.** The projection does not hold `spec.forProvider`, `status.atProvider` or `managedFields` ([ADR-0003](0003-memory-and-caching.md)), so the detail view fetches the object when a user opens it.

- **Cache key:** the object's UID and `resourceVersion`. The index already knows the current `resourceVersion` from the watch, so a cached body is served only while it is still current. There is no TTL to tune and no stale YAML.
- **Cache size:** 256 raw JSON bodies. At the measured mean of 20 KB and maximum of 52 KB per managed resource, that is 5 MiB typical and 13 MiB worst case.
- **Who fetches:** the serving pod. A detail GET is driven by a user's click, not by cluster size, and it shares the client-side rate limit with ingestion.
- **Secret block:** the read-only client wrapper refuses group `""`, resource `secrets` before a request is built. A composed Secret is a ref-only node with no detail view. This holds even if someone grants the ServiceAccount Secret access by mistake.
- **Redaction:** per-GVK JSONPath rules run inside the wrapper, on the response body, before it reaches the cache or a handler. No code path sees an unredacted object.
- **Default view:** `managedFields` is hidden unless asked for, as `kubectl` does.

## Why not the store

Storing full objects would put about 1 GiB of provider payload on disk at 50k objects, written on every reconcile. It would also make the store a second copy of data that can hold sensitive values, which is the property the handoff asks the store never to have. The live GET costs one API request per click and nothing at rest.

## Consequences

- The detail view needs the API server to be reachable. When it is not, the UI still shows the projection (conditions, refs, labels) and says the full object is unavailable.
- An object deleted between the list and the click returns 404. The UI shows the last known projection and marks it deleted.
- A revision diff of two CompositionRevisions is two live GETs and a diff on the server.

## Not measured

Latency of a single GET was not benchmarked. It is one request for one object, and the API server serves it from its cache.

## As built

- **No cache.** Every open of the YAML tab is one live GET. What is shown is what the API server holds at that moment, with its `resourceVersion` beside it. The cache can be added if GET volume ever shows up on the API server; nothing so far suggests it will.
- **Any indexed object has YAML,** not only managed resources: composites, claims, packages and their revisions, definitions, compositions, usages, provider configs, operations.
- **Identity check.** The fetched object's UID must match the indexed one. An object deleted and recreated under the same name answers 404 instead of being shown as the old one.
- **Left out of the view:** `metadata.managedFields` and the `kubectl.kubernetes.io/last-applied-configuration` annotation. The response lists what was left out, and the page says so.
- **Events** are a second live GET, `/api/v1/events` filtered on the object's UID. Without permission to read events the tab says so and the rest of the page works.
- **Not built:** per-GVK redaction rules, the option to show `managedFields`, and the revision diff. A custom resource that carries a credential inline in its spec is shown as it is; Secrets themselves remain unreadable.
