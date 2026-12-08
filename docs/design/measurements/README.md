# M0 measurements

The numbers the design doc and ADRs cite. [RESULTS.md](RESULTS.md) has every table; the JSON files beside it are the raw output of each experiment.

## How to reproduce

```sh
OBJECTS=50000 WORK=/var/tmp/planespotter-bench hack/bench/run.sh
hack/bench/report.py /var/tmp/planespotter-bench/results > docs/design/measurements/RESULTS.md
```

See [hack/README.md](../../../hack/README.md) for what the load generator creates and what each experiment asks.

## Environment

| | |
| --- | --- |
| Machine | 4 vCPU (Intel Xeon, 2.1 GHz), 15 GiB memory, one VM |
| Kubernetes | kube-apiserver and etcd 1.36.2 from envtest, `WatchList` feature gate on, etcd with `unsafe-no-fsync` |
| Go | 1.26, client-go 0.37.3 |
| SQLite | `modernc.org/sqlite` 1.64.0 (pure Go), WAL, `synchronous=NORMAL` |
| Bitmaps | `RoaringBitmap/roaring` v2.33.2 |
| Layout | Node 22, elkjs, @dagrejs/dagre, d3-hierarchy |
| Cluster content | 50,025 objects in 1,740 composite trees, 316 watched kinds of which 60 hold objects, 2,000 unrelated ConfigMaps |

Everything ran on the one machine: the API server, etcd, the load generator and the process under test shared four cores.

## How to read the numbers

- **Each ingestion run is its own process.** Peak RSS is the process's high-water mark, so it belongs to one strategy.
- **Live heap** is the Go heap after two forced collections: what the process must keep, not what it happened to be holding.
- **The client is unthrottled.** The benchmark measures what a strategy costs when nothing holds it back. The product adds a rate limit.
- **The API server ran with `GOGC=30` during the strategy comparison.** At the default it grows to about 10 GiB after serving 50k objects once, which leaves no room on this machine for the strategy that caches whole objects. A lower GC target costs the API server CPU and so makes every sync somewhat slower. The churn runs used the default.
- **Cold and warm.** "Cold" is the first sync after the API server itself restarted. "Warm" is any later sync.
- **Write-to-index latency includes the write.** The load generator stamps a change before sending it, so the figure includes the API server's handling of the write.
- **Graph, query and store** ran on the projections dumped from a real sync, not on synthetic records.

## What these numbers are not

They are from a prototype in `hack/`, written to compare options. The product does not exist yet. M1 points the same harness at the real binary, and from then on a regression of more than 10% fails the build, as the handoff requires.
