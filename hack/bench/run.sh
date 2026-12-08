#!/usr/bin/env bash
# Runs every M0 measurement in order against a throwaway envtest cluster and
# leaves one JSON file per experiment in $OUT. See hack/README.md.
#
#   OBJECTS=50000 WORK=/var/tmp/planespotter-bench hack/bench/run.sh
#
# Needs Go and about 12 GiB of free memory at 50,000 objects: the API server
# alone holds several GiB once it caches that many upjet-sized objects.
set -euo pipefail

HACK="$(cd "$(dirname "$0")/.." && pwd)"
OBJECTS="${OBJECTS:-50000}"
K8S_VERSION="${K8S_VERSION:-1.36.2}"
WORK="${WORK:-$(mktemp -d)}"
OUT="${OUT:-$WORK/results}"
SEED="${SEED:-7}"
mkdir -p "$WORK/bin" "$WORK/tmp" "$WORK/etcd" "$OUT"
export KUBECONFIG="$WORK/kubeconfig"
export TMPDIR="$WORK/tmp"

echo "== build"
(cd "$HACK" && go build -o "$WORK/bin/bench" ./bench && go build -o "$WORK/bin/loadgen" ./loadgen)
if [ -z "${KUBEBUILDER_ASSETS:-}" ]; then
  GOBIN="$WORK/bin" go install sigs.k8s.io/controller-runtime/tools/setup-envtest@latest
  KUBEBUILDER_ASSETS="$("$WORK/bin/setup-envtest" use "$K8S_VERSION" --bin-dir "$WORK/envtest" -p path)"
fi
export KUBEBUILDER_ASSETS
bench="$WORK/bin/bench"
loadgen="$WORK/bin/loadgen"

cluster_pid=""
# start_cluster [GOGC]: the Go GC target for the API server and etcd. A lower
# value trades their CPU for memory, which is what lets the run that caches
# whole objects fit beside a 50k-object API server on a 16 GiB machine.
start_cluster() {
  rm -f "$KUBECONFIG"
  GOGC="${1:-100}" "$bench" cluster --kubeconfig-out "$KUBECONFIG" --data-dir "$WORK/etcd" >"$WORK/cluster.log" 2>&1 &
  cluster_pid=$!
  for _ in $(seq 120); do [ -s "$KUBECONFIG" ] && return 0; sleep 1; done
  echo "cluster did not start; see $WORK/cluster.log" >&2; exit 1
}
stop_cluster() {
  [ -n "$cluster_pid" ] && kill -TERM "$cluster_pid" 2>/dev/null && wait "$cluster_pid" 2>/dev/null || true
  cluster_pid=""
}
trap stop_cluster EXIT

# ingest NAME [ENV=VALUE...] -- FLAGS...: one ingestion run in its own
# process, so peak memory belongs to that strategy alone.
ingest() {
  local name="$1"; shift
  local envs=()
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  echo "== ingest $name"
  env "${envs[@]}" "$bench" ingest --out "$OUT/ingest-$name.json" "$@" >/dev/null
}

all_strategies() {
  local p="$1"
  ingest "$p-slim" -- --strategy slim
  ingest "$p-slim-watchlist" -- --strategy slim --watch-list
  ingest "$p-reflector-project" KUBE_FEATURE_WatchListClient=false -- --strategy reflector-project
  ingest "$p-reflector-project-watchlist" KUBE_FEATURE_WatchListClient=true -- --strategy reflector-project
  ingest "$p-informer-strip" KUBE_FEATURE_WatchListClient=false -- --strategy informer-strip
  ingest "$p-informer-strip-watchlist" KUBE_FEATURE_WatchListClient=true -- --strategy informer-strip
  ingest "$p-informer-full" KUBE_FEATURE_WatchListClient=false -- --strategy informer-full
  ingest "$p-informer-full-watchlist" KUBE_FEATURE_WatchListClient=true -- --strategy informer-full
}

echo "== empty cluster: what do idle watches cost"
start_cluster
"$loadgen" install
all_strategies idle
"$bench" ssar --out "$OUT/ssar.json" >/dev/null

echo "== generate $OBJECTS objects"
"$loadgen" generate --objects "$OBJECTS" --seed "$SEED" --index-out "$WORK/index.jsonl"

# A fresh API server holds one copy of each object. The one that just took
# 100k writes holds a great deal more, which would be measuring loadgen.
rss() {
  ps -o rss=,comm= -C kube-apiserver,etcd | awk -v when="$1" '{printf "{\"when\":\"%s\",\"process\":\"%s\",\"rss_mib\":%d}\n",when,$2,$1/1024}' >>"$OUT/control-plane-rss.jsonl" || true
}

echo "== cold API server: first sync after a restart, paged"
stop_cluster
start_cluster 30
sleep 20
rss "restarted, before any list (GOGC=30)"
ingest cold-slim -- --strategy slim

echo "== cold API server: first sync after a restart, streaming"
stop_cluster
start_cluster 30
sleep 20
ingest cold-slim-watchlist -- --strategy slim --watch-list
rss "after first full sync (GOGC=30)"

echo "== bytes per object"
"$bench" bytes --out "$OUT/bytes.json" >/dev/null

all_strategies full
ingest full-slim-memlimit GOMEMLIMIT=256MiB -- --strategy slim
ingest full-slim-serial -- --strategy slim --parallel 1
ingest full-slim-parallel4 -- --strategy slim --parallel 4

# churn NAME LATENCY CHURN_FLAGS...: sync, then start loadgen churn and
# measure write-to-index latency while it runs.
churn() {
  local name="$1" window="$2"; shift 2
  echo "== churn $name"
  rm -f "$WORK/ready"
  "$bench" ingest --strategy slim --watch-list --latency "$window" --ready-file "$WORK/ready" \
    --dump "$WORK/projections.gob" --out "$OUT/ingest-churn-$name.json" >/dev/null &
  local pid=$!
  while [ ! -f "$WORK/ready" ]; do sleep 1; done
  "$loadgen" churn --index "$WORK/index.jsonl" --workers 64 "$@" | tee "$OUT/churn-$name.txt"
  wait "$pid"
}

echo "== restart with the default GC target for the churn runs"
stop_cluster
start_cluster
sleep 20
ingest warmup -- --strategy slim --watch-list
rm -f "$OUT/ingest-warmup.json"
rss "after full sync (GOGC=100)"
churn 1pct 120s --duration 130s
churn 200 90s --rate 200 --duration 100s

stop_cluster

echo "== graph, query, store"
"$bench" graph --dump "$WORK/projections.gob" --dir "$WORK/tmp" --out "$OUT/graph.json" >/dev/null
"$bench" query --dump "$WORK/projections.gob" --dir "$WORK/tmp" --out "$OUT/query.json" >/dev/null
"$bench" store --dump "$WORK/projections.gob" --dir "$WORK/tmp" --out "$OUT/store.json" >/dev/null

if command -v npm >/dev/null; then
  echo "== layout engines"
  (cd "$HACK/bench/layout" && npm ci --no-audit --no-fund >/dev/null && node layout.mjs "$OUT/layout.json" >/dev/null)
fi

echo "results in $OUT"
