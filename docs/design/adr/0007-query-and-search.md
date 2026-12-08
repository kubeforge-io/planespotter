# ADR-0007: Query and search

Status: accepted. As built: one plain (uncompressed) bitset per value of each filter key, 19 KB per value at 150,000 objects, instead of roaring bitmaps; name and label filters scan only what the other filters left. Measured at 150,000 objects: 0.9 to 2 ms per list request with total and facets, 13 ms for a name substring, against 23 to 93 ms for the linear pass it replaced (`go test ./internal/index -bench Query`).

## Must hold

The filter grammar returns in p95 under 100 ms with faceted counts, and lists never scan.

## Options

1. **Secondary indexes in memory:** one compressed bitmap per field value.
2. **Indexed columns in the store:** SQLite here, with a label table. The handoff also names PostgreSQL with GIN on labels.

## Measured

1,800 queries in nine shapes, from one selective term to no filter at all, half of them with a cursor into the middle of the result. Each returns a page of 100 rows sorted by namespace and name, the total, and counts per kind, namespace, Ready and Synced. Time includes serializing the response (`measurements/query.json`).

|  | In memory | SQLite |
| --- | --- | --- |
| p50 (ms) | 0.48 | 74.3 |
| p95 (ms) | 0.93 | 189.7 |
| p99 (ms) | 1.10 | 205.1 |
| Slowest (ms) | 1.26 | 227.5 |
| Build index (ms) | 109 | 1,202 |
| Footprint (MiB) | 1.4 | 17.1 |

By shape, p95 in milliseconds:

| Query shape | In memory | SQLite |
| --- | --- | --- |
| `(all)` | 1.13 | 37.3 |
| `kind` | 1.06 | 204.4 |
| `kind ns` | 0.90 | 196.2 |
| `kind ns ready provider label` | 0.88 | 195.8 |
| `label ready:false` | 0.47 | 200.5 |
| `label team` | 0.92 | 34.4 |
| `ns ready:false` | 0.75 | 85.7 |
| `ready:false` | 0.62 | 97.8 |
| `synced:false provider` | 0.39 | 142.2 |

The SQLite side is a straightforward schema with five composite indexes and `ANALYZE`, on the pure-Go driver. It could be tuned, and the C library is faster. Neither closes a gap of two orders of magnitude, most of which is the four `GROUP BY` passes that facets need.

## Decision

**Option 1: bitmap indexes in memory.**

- **Index:** a roaring bitmap of object IDs per value of kind, namespace, group, provider, Ready, Synced, state, each label, composition, ProviderConfig and normalized error message.
- **Filter:** intersect the bitmaps the query names.
- **Facets:** for each facet value, the size of its intersection with the result. No rows are touched.
- **Page:** objects have a rank in (namespace, name, UID) order. The page is the 100 lowest ranks in the result set after the cursor, found in one pass over the result set.
- **Cursor:** the (namespace, name, UID) of the last row. Pages are stable while objects come and go.
- **Updates:** a changed projection is diffed against the old one and only the affected bitmaps change. The rank order is rebuilt when objects are added or removed, at most once per update tick; a status flip does not touch it.

"Lists never scan" holds in this sense: no query reads objects outside its result set, and no query's cost depends on the size of the corpus. The page step is linear in the result set, which the measurements include: the unfiltered query over all 50k objects is in the table.

### Grammar

```
query   = term { " " term }
term    = [ "-" ] key ":" value | text
key     = kind | group | ns | name | ready | synced | state | provider
        | label | composition | revision | providerconfig | error | owner
value   = word | quoted | word "=" word        (label:env=prod)
```

- Terms are ANDed. A repeated key is ORed (`ns:team-a ns:team-b`). A leading `-` negates.
- `provider:aws` matches on the package that owns the kind's CRD, not on a substring of the group.
- Bare text matches names by substring.
- The parser is the only parser. The UI builds queries as strings and the server returns the parsed form, so the two cannot disagree. It is fuzzed in CI.

### Error clusters

An error cluster is the bitmap for one normalized message ([ADR-0005](0005-history.md)). The cluster view is a facet over `error`, sorted by count, and each cluster is itself a query (`error:<id>`), so it filters, pages and deep-links like any other list.

## Consequences

- **Name substring search is the one linear step.** In 1.0, bare text scans the name dictionary, which at 50k names is well under a millisecond. If 100k-plus corpora make it matter, a trigram index over names is the fix.
- **Index memory is small:** 1.4 MiB at 50k objects, built in 109 ms.
- **No full-text search over specs.** Search covers projected fields.
