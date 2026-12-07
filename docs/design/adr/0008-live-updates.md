# ADR-0008: Live updates

Status: accepted, simplified in implementation. What is built: the stream at `/api/v1/stream` carries no data, only a notice that the index changed, at most once every 2 s, and the browser refetches what it shows. Reads cost about 1 ms at 150,000 objects, so refetching is cheaper to build and to reason about than numbered batches with replay, and a reconnect needs nothing special. The batch protocol below is kept as the design to return to if refetching ever becomes the bottleneck.

## Must hold

Changes reach open browsers in p99 under 2 s without the browser polling.

## Options

1. **Server-Sent Events.**
2. **WebSocket.**

## Decision

**Server-Sent Events, with numbered batches and resync on reconnect.**

- **Why SSE:** updates flow one way. SSE is a GET, so the router stays GET-only ([ADR-0013](0013-read-only-guarantee.md)). It passes through `kubectl port-forward`, oauth2-proxy and every ingress without upgrade configuration, and the browser reconnects by itself.
- **Batches:** the server coalesces changes on a 250 ms tick. A batch has a sequence number and the leader's term.
- **Subscriptions:** a browser opens one stream per tab and names the views it shows: a list query, a tree root, an object. The server sends only changes that affect those views, as rows and nodes to patch, never as "something changed, refetch".
- **Reconnect:** the browser sends `Last-Event-ID`. If the server still has the batches since then (it keeps two minutes), it replays them. Otherwise it sends a `resync` event and the browser refetches its views over REST.
- **Backpressure:** each connection has a bounded queue. A client that falls behind is sent `resync` and its queue is cleared; it never slows the others.
- **Index state:** every response and every stream carries whether the index is complete, syncing or stale, so the UI can show "index incomplete" from first paint.


## Measured

`loadgen churn` stamps each write. The ingester reports the time from that stamp to the change being applied to its index (`measurements/ingest-churn-*.json`). The stamp is taken before the write is sent, so every figure includes the API server's own write latency.

| Churn | Changes/s seen | p50 (ms) | p95 (ms) | p99 (ms) | Max (ms) | Ingest CPU per change (ms) |
| --- | --- | --- | --- | --- | --- | --- |
| 1% of leaves per minute | 7.8 | 12 | 20 | 25 | 45 | 0.80 |
| 200 changes/s requested | 178.9 | 104 | 369 | 487 | 5,593 | 0.58 |

The machine could not produce 200 changes per second. With the API server, etcd, the load generator and the ingester on four cores, the load generator reached 179 per second, dropped 1,681 writes it had no free writer for, and saw its own writes take 282 ms at p50 and 898 ms at p99. At 1% per minute the same writes took 12 ms.

**Against the 2 s budget:** at 179 changes per second on a saturated machine, p99 write-to-index was 487 ms, write included. That leaves about 1.5 s for one 250 ms tick, the network and the render. The slowest single change took 5.6 s. The budget is stated at p99, but the cause of that one is not known, and M1 should find it.

**Ingest cost:** 0.58 ms of CPU per change, each a 20 KB object decoded to a projection. At 200 changes per second that is 12% of a core.

## Not measured

The path from the index to a browser: batching, the SSE write and the render. It is not built. It adds at most one 250 ms tick plus a network hop, and M3 measures change-to-screen end to end in a browser test.

## Consequences

- **HTTP/1.1 allows six connections per origin.** One stream per tab means a seventh tab stalls when the UI is served over HTTP/1.1, which is the case behind `kubectl port-forward`. The UI multiplexes all of a tab's subscriptions over one stream, and the recipes for ingress recommend HTTP/2. A SharedWorker that shares one stream across tabs is a later option.
- **Proxies buffer.** The server sends a comment line every 15 s and sets `X-Accel-Buffering: no`. The ingress recipes list the settings that matter for NGINX, Traefik and Envoy Gateway.
- **Subscriptions are in the URL**, so they are bounded: at most 16 views per stream.
