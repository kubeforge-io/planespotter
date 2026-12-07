# ADR-0005: History

Status: accepted, with storage revised after M0 review. The mechanism below stands. Until a history backend exists ([ADR-0004](0004-no-bundled-store.md)), transitions are kept in a bounded ring in memory and are lost on restart; the retention and file-size settings below describe that later backend.

## Must hold

Kubernetes keeps Events for about an hour by default, which is too short to answer "when did this go Ready=False".

## Decision

**Record condition transitions and Warning events in the bundled store, with a retention window.**

- **What is a transition:** a change in a condition's status, reason or normalized message on an indexed object. The ingester compares each incoming projection with the one it replaces.
- **What is not:** a message that differs only in identifiers. A failing upjet resource gets a new request ID in its message on every reconcile. Recording each of those would write a row per failing object per minute and say nothing new.
- **Normalization:** UUIDs, timestamps, ARNs and resource paths, request IDs, availability-zone letters and long identifiers are replaced with placeholders. The normalized text is stored once in a dictionary and referenced by ID.
- **Row:** timestamp, object UID, kind, namespace, name, condition type, status, reason, message ID. Kind, namespace and name are kept so history still reads after the object is gone.
- **Warning events:** stored the same way, keyed by the object they are about.
- **Retention:** rows older than `store.retention` (72 h by default) are deleted in the background. If the file reaches `store.maxSize`, the oldest rows go first.
- **Without a store:** the last 8 transitions per object are kept in memory, so the timeline on an object page degrades instead of disappearing.

The same normalized message ID is the key for error clusters ([ADR-0007](0007-query-and-search.md)). History and error clustering share one dictionary and one normalizer.

## Measured

One million transitions drawn from the benchmark cluster's failing objects, each with fresh identifiers in its message (`measurements/store.json`):

| History, 1,000,000 transitions |  |
| --- | --- |
| Bytes per row, message stored inline | 300 |
| Bytes per row, normalized message by ID | 142 |
| Insert rate (rows/s) | 8,404 |
| Commit of 200 rows, p50 / p99 (ms) | 19.7 / 51.7 |
| History for one object, p95 (ms) | 0.19 |
| Delete the oldest 10% (ms) | 1,159 |
| Distinct messages, raw | 256,420 |
| Distinct messages, normalized | 6 |

The normalizer reduced 256,420 distinct raw messages to 6, which is the number of error templates the generator has. That proves the mechanism and little else: the rules were written against the generator's own messages.

## Consequences

- **The normalizer is a product surface.** Too little normalization and clusters fragment; too much and different errors merge. It needs a test suite built from real provider error messages (AWS, Azure, GCP, Terraform-wrapped), which the recorded fixtures supply. It lives in the semantics package and is versioned: a change to it rebuilds the dictionary.
- **The exact message is not in history.** History shows the normalized text. The current exact message is in the projection and on the detail view. This is the price of rows that are 142 bytes instead of 300.
- **History starts at install.** Planespotter cannot recover transitions that happened before it was watching. On first start it seeds one row per unhealthy object from `lastTransitionTime`, so "since when" has an answer from the first minute.
- **Clock source:** the timestamp is the condition's `lastTransitionTime` when the transition changed status, and Planespotter's own clock otherwise.
