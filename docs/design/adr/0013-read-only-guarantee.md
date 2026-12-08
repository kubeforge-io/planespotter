# ADR-0013: The read-only guarantee and its two exceptions

Status: accepted by the project owner on 2026-12-07; the wording below is proposed

## Context

The handoff states "no write verbs anywhere (code, RBAC, API)". Two things it also asks for are write calls:

- **The startup access check.** A SelfSubjectAccessReview is a `create` on `authorization.k8s.io`.
- **Leader-elected ingestion.** Leader election writes a `coordination.k8s.io` Lease.

The alternatives were raised before M0 started: infer access from a 403 on LIST instead of asking, and split ingest and serve into separate workloads instead of electing a leader. The project owner chose to keep both features and accept both writes.

## Decision

Planespotter makes exactly two kinds of write call, and the guarantee is restated to say so:

> Planespotter never creates, changes or deletes any object it shows. It writes one Lease in its own namespace when it runs more than one replica, and it asks the API server what it is allowed to read.

| Write | Target | Granted by | When |
| --- | --- | --- | --- |
| `create selfsubjectaccessreviews` | Nothing is stored. The API server answers and forgets. | `system:basic-user`, which every authenticated identity has. The chart grants nothing. | Once per discovered kind, at start and when a CRD appears. |
| `create`, `get`, `update` on one Lease | `leases/<release>-leader` in the release namespace | A namespaced Role in the chart. `update` is limited by `resourceNames`. | Only when `replicaCount > 1`. |

The three layers from the handoff stay, each with the exception written down:

- **RBAC:** the ClusterRole has `get`, `list` and `watch` only. The Lease Role is namespaced, names one object, and is rendered only when `replicaCount > 1`. A default install has no write verb in any role.
- **Router:** GET and HEAD only. Every other method returns 405 before any middleware runs. Neither exception is reachable from HTTP.
- **Code:** the Kubernetes client wrapper exposes `Get`, `List` and `Watch`. The two write calls live in two small packages, `internal/kube/access` and `internal/kube/election`. The lint rule that fails CI on `Create`, `Update`, `Patch` or `Delete` allows exactly those two import paths, and a test asserts that the allowlist has two entries.

## Measured cost of the access check

One SelfSubjectAccessReview takes 1.2 ms. For 316 kinds that is 385 ms one at a time and 87 ms with 16 in flight. The check runs beside the first sync and does not gate it.

## Consequences

- **Marketing:** "zero writes" is not a claim the project can make. "Never writes to anything it shows" is, and the chart README says which two calls exist and why.
- **A 403 still counts.** The access check is advisory. If a LIST or WATCH returns 403, the kind is marked unobservable whatever the review said, because RBAC can change after start.
- **Single replica is write-free at rest.** With `replicaCount: 1` there is no Lease and no Role for it.
