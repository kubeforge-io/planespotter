#!/usr/bin/env python3
"""Renders the JSON results of hack/bench/run.sh as Markdown tables.

    hack/bench/report.py RESULTS_DIR > docs/design/measurements/RESULTS.md

Each table is also available by name to other scripts through tables().
"""
import json
import os
import sys


def load(d, name):
    path = os.path.join(d, name)
    if not os.path.exists(path):
        return None
    with open(path) as f:
        return json.load(f)


def table(header, rows):
    out = ["| " + " | ".join(header) + " |", "| " + " | ".join("---" for _ in header) + " |"]
    out += ["| " + " | ".join(str(c) for c in r) + " |" for r in rows]
    return "\n".join(out)


def num(x, digits=0):
    return f"{x:,.{digits}f}"


def secs(ms):
    return num(ms / 1000, 1)


STRATEGIES = [
    ("1. Informers, whole objects", "informer-full"),
    ("2. Informers, stripped after decode", "informer-strip"),
    ("3. Reflectors, projecting store", "reflector-project"),
    ("4. Slim client", "slim"),
]


def ingest_rows(d, prefix, names):
    rows = []
    for label, key in names:
        r = load(d, f"ingest-{prefix}-{key}.json")
        if r is None:
            continue
        m = r["after_sync"]
        rows.append([label, secs(r["sync_ms"]), num(m["cpu_seconds"], 1), num(m["heap_live_mib"]),
                     num(m["peak_rss_mib"]), r["list_requests"], r["watch_requests"]])
    return rows


INGEST_HEADER = ["Strategy", "Sync (s)", "CPU (s)", "Live heap (MiB)", "Peak RSS (MiB)", "LIST", "WATCH"]


def tables(d):
    t = {}

    names = []
    for label, key in STRATEGIES:
        names.append((label + ", LIST", key))
        names.append((label + ", streaming list", key + "-watchlist"))
    t["ingest"] = table(INGEST_HEADER, ingest_rows(d, "full", names))
    t["idle"] = table(INGEST_HEADER, ingest_rows(d, "idle", names))

    rows = []
    for label, key in [("1 kind at a time", "slim-serial"), ("4", "slim-parallel4"), ("16 (default)", "slim"),
                       ("16, GOMEMLIMIT=256MiB", "slim-memlimit")]:
        r = load(d, f"ingest-full-{key}.json")
        if r:
            rows.append([label, secs(r["sync_ms"]), num(r["after_sync"]["cpu_seconds"], 1), num(r["after_sync"]["peak_rss_mib"])])
    t["parallel"] = table(["Kinds syncing at once (paged LIST)", "Sync (s)", "CPU (s)", "Peak RSS (MiB)"], rows)

    rows = []
    for label, key in [("Paged LIST, cold API server", "cold-slim"), ("Streaming list, cold API server", "cold-slim-watchlist"),
                       ("Paged LIST, warm API server", "full-slim"), ("Streaming list, warm API server", "full-slim-watchlist")]:
        r = load(d, f"ingest-{key}.json")
        if r:
            rows.append([label, secs(r["sync_ms"]), r["responses_429"], num(r["bytes_read_mib"])])
    t["cold"] = table(["First sync of 50k objects", "Time (s)", "429 responses", "Read (MiB)"], rows)

    b = load(d, "bytes.json")
    if b:
        rows = []
        for label, key in [("Managed resources", "managed_resources"), ("Composites and claims", "composites_and_claims")]:
            c = b[key]
            rows += [
                [label + ": JSON, whole", num(c["json_full"]["mean"]), num(c["json_full"]["p50"]), num(c["json_full"]["p95"]), num(c["json_full"]["max"])],
                ["JSON, without managedFields", *(num(c["json_without_managed_fields"][k]) for k in ("mean", "p50", "p95", "max"))],
                ["JSON, without managedFields, forProvider, atProvider", *(num(c["json_stripped"][k]) for k in ("mean", "p50", "p95", "max"))],
                ["Go heap, whole, as generic maps", num(c["heap_unstructured_full"]), "", "", ""],
                ["Go heap, stripped, as generic maps", num(c["heap_unstructured_stripped"]), "", "", ""],
                ["Go heap, projection", num(c["heap_projection"]), "", "", ""],
            ]
        t["bytes"] = table(["Bytes per object", "Mean", "p50", "p95", "Max"], rows)

    g = load(d, "graph.json")
    if g:
        m, s = g["memory"], g["sqlite"]
        t["graph"] = table(["", "In memory", "SQLite"], [
            ["Build from 50k projections (ms)", num(m["build_ms"]), num(s["build_ms"])],
            ["One health change, with rollup (µs)", num(m["flip_us"], 2), num(s["flip_us"])],
            ["Same, 200 changes per transaction (µs each)", "n/a", num(s["flip_batched_us"])],
            [f"Read a {num(g['subtree_nodes'])}-node subtree (ms)", num(m["subtree_ms"], 1), num(s["subtree_ms"], 1)],
            ["Find the deepest failing descendant (µs)", num(m["deepest_failure_us"], 1), num(s["deepest_failure_us"])],
            ["Footprint (MiB)", num(m["footprint_mib"], 1), num(s["footprint_mib"], 1)],
        ])

    q = load(d, "query.json")
    if q:
        m, s = q["memory"], q["sqlite"]
        t["query"] = table(["", "In memory", "SQLite"], [
            ["p50 (ms)", num(m["overall"]["p50_ms"], 2), num(s["overall"]["p50_ms"], 1)],
            ["p95 (ms)", num(m["overall"]["p95_ms"], 2), num(s["overall"]["p95_ms"], 1)],
            ["p99 (ms)", num(m["overall"]["p99_ms"], 2), num(s["overall"]["p99_ms"], 1)],
            ["Slowest (ms)", num(m["overall"]["max_ms"], 2), num(s["overall"]["max_ms"], 1)],
            ["Build index (ms)", num(m["build_ms"]), num(s["build_ms"])],
            ["Footprint (MiB)", num(m["footprint_mib"], 1), num(s["footprint_mib"], 1)],
        ])
        t["query_shapes"] = table(["Query shape", "In memory", "SQLite"], [
            [f"`{k}`", num(m["by_shape"][k]["p95_ms"], 2), num(s["by_shape"][k]["p95_ms"], 1)] for k in sorted(m["by_shape"])])

    st = load(d, "store.json")
    if st:
        sn, h = st["snapshot"], st["history"]
        t["store"] = table(["Snapshot of 50k projections", "Write (ms)", "Read (ms)", "Size (MiB)"], [
            ["SQLite table, one JSON row per object", num(sn["sqlite_write_ms"]), num(sn["sqlite_read_ms"]), num(sn["sqlite_mib"], 1)],
            ["Single gob file", num(sn["gob_file_write_ms"]), num(sn["gob_file_read_ms"]), num(sn["gob_file_mib"], 1)],
        ])
        t["history"] = table(["History, 1,000,000 transitions", ""], [
            ["Bytes per row, message stored inline", num(h["bytes_per_row_raw_message"])],
            ["Bytes per row, normalized message by ID", num(h["bytes_per_row_normalized"])],
            ["Insert rate (rows/s)", num(h["insert_rows_per_sec"])],
            ["Commit of 200 rows, p50 / p99 (ms)", f"{num(h['commit_batch_of_200']['p50_ms'], 1)} / {num(h['commit_batch_of_200']['p99_ms'], 1)}"],
            ["History for one object, p95 (ms)", num(h["history_for_one_object"]["p95_ms"], 2)],
            ["Delete the oldest 10% (ms)", num(h["delete_oldest_10pct_ms"])],
            ["Distinct messages, raw", num(h["distinct_raw_messages"])],
            ["Distinct messages, normalized", num(h["distinct_normalized_messages"])],
        ])

    rows = []
    for label, key in [("1% of leaves per minute", "1pct"), ("200 changes/s requested", "200")]:
        r = load(d, f"ingest-churn-{key}.json")
        if r and r.get("churn"):
            c, w = r["churn"], r["churn"]["write_to_index"]
            rows.append([label, num(c["events_per_sec"], 1), num(w["p50_ms"]), num(w["p95_ms"]), num(w["p99_ms"]), num(w["max_ms"]),
                         num(c["cpu_seconds"] * 1000 / max(c["events"], 1), 2)])
    t["churn"] = table(["Churn", "Changes/s seen", "p50 (ms)", "p95 (ms)", "p99 (ms)", "Max (ms)", "Ingest CPU per change (ms)"], rows)

    lay = load(d, "layout.json")
    if lay:
        f, c = lay["full_tree"], lay["collapsed_tree"]
        t["layout"] = table(["Layout engine", f"Full tree, {num(f['nodes'])} nodes (ms)", f"Collapsed, {num(c['nodes'])} nodes (ms)"], [
            ["ELK layered", num(f["elk_layered_ms"]), num(c["elk_layered_ms"])],
            ["ELK mrtree", num(f["elk_mrtree_ms"]), num(c["elk_mrtree_ms"])],
            ["dagre", num(f["dagre_ms"]), num(c["dagre_ms"])],
            ["d3-hierarchy tidy tree", num(f["d3_tidy_tree_ms"], 1), num(c["d3_tidy_tree_ms"], 1)],
        ])

        w = lay.get("whole_cluster_100k")
        if w:
            t["layout_cluster"] = table(["One drawing of a whole cluster", ""], [
                ["Nodes", num(w["nodes"])], ["Tidy-tree layout (ms)", num(w["d3_tidy_tree_ms"])],
                ["JSON payload (MiB)", num(w["json_payload_mib"], 1)],
                ["Drawing height at 44 px per node (px)", num(w["drawing_height_px"])]])

    s = load(d, "ssar.json")
    if s:
        t["ssar"] = table(["SelfSubjectAccessReview", ""], [
            ["Kinds", s["kinds"]], ["One at a time (ms)", num(s["sequential_ms"])],
            ["16 in flight (ms)", num(s["parallel_16_ms"])], ["Per review (ms)", num(s["per_review_ms"], 2)]])

    path = os.path.join(d, "control-plane-rss.jsonl")
    if os.path.exists(path):
        with open(path) as f:
            rows = [[r["when"], r["process"], num(r["rss_mib"])] for r in map(json.loads, f)]
        t["control_plane"] = table(["When", "Process", "RSS (MiB)"], rows)
    return t


SECTIONS = [
    ("Bytes per object", "bytes"),
    ("Ingestion strategies at 50k objects, warm API server", "ingest"),
    ("Ingestion strategies with no objects: the cost of idle watches", "idle"),
    ("Sync concurrency", "parallel"),
    ("Cold and warm API server", "cold"),
    ("Write-to-index latency under churn", "churn"),
    ("Graph model", "graph"),
    ("Query", "query"),
    ("Query, p95 by shape (ms)", "query_shapes"),
    ("Store: snapshot", "store"),
    ("Store: history", "history"),
    ("Access check", "ssar"),
    ("Layout engines", "layout"),
    ("Whole-cluster drawing", "layout_cluster"),
    ("Control plane memory", "control_plane"),
]

if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    t = tables(sys.argv[1])
    print("# Results\n\nGenerated by `hack/bench/report.py` from the JSON files in this directory. Do not edit by hand.")
    for title, key in SECTIONS:
        if key in t:
            print(f"\n## {title}\n\n{t[key]}")
