# ADR-0006: Graph model and health

Status: proposed, awaiting M0 review

## Must hold

Rollup is recomputed incrementally, so one flapping managed resource never triggers a full recompute. v1 and v2 ref shapes are handled in one model.

## Options

1. **Adjacency lists in memory**, with each node carrying a count of its unhealthy descendants. A health change adjusts the counts of its ancestors.
2. **Graph tables in the store**, read and updated with recursive queries.

## Measured

Both were built from the same 50,025 projections (48,285 edges) and asked the same questions (`measurements/graph.json`). The subtree is a 2,001-node tree, read and serialized to JSON.

|  | In memory | SQLite |
| --- | --- | --- |
| Build from 50k projections (ms) | 36 | 360 |
| One health change, with rollup (µs) | 0.03 | 157 |
| Same, 200 changes per transaction (µs each) | n/a | 102 |
| Read a 2,001-node subtree (ms) | 1.6 | 12.2 |
| Find the deepest failing descendant (µs) | 12.2 | 7,482 |
| Footprint (MiB) | 3.2 | 3.4 |

SQLite meets the tree budget too, and at 200 changes per second its rollup would cost 3% of a core. Where it falls short is the root-cause read. A list page of 100 unhealthy composites that shows each one's deepest failure costs 100 × 7.5 ms in SQLite, three quarters of a second, against about 1 ms in memory. Root cause on every row is the product's main promise, so that read has to be nearly free.

## Decision

**Option 1: adjacency lists in memory with ancestor counters.**

### Edges

| Edge | From | Source field |
| --- | --- | --- |
| composes | composite → composed resource | `spec.crossplane.resourceRefs` (v2) or `spec.resourceRefs` (v1) |
| claims | claim → composite | `spec.resourceRef`, checked against the composite's `spec.claimRef` |
| uses | Usage or ClusterUsage → used and using resources | `spec.of`, `spec.by` |
| configured by | managed resource → ProviderConfig | `spec.providerConfigRef` |
| runs | Composition → Function; Operation → Function | pipeline steps |
| depends on | package → package | the Lock |

Only **composes** and **claims** edges take part in health rollup, and those form a forest. The others are lookups: "which managed resources use this ProviderConfig" must not turn one ProviderConfig into the parent of ten thousand nodes.

Both ref shapes are read into the same ref list at decode time. Nothing downstream of the decoder knows which Crossplane version an object came from.

### Node states

| State | Meaning |
| --- | --- |
| Healthy | The kind's health rule passes |
| Unhealthy | The rule fails; carries the failing condition |
| Unknown | No rule applies and there are no conditions |
| Deleting | Has a deletion timestamp |
| Missing | A ref points at an object that is not in the index |
| Unobservable (RBAC) | A ref points at a kind Planespotter may not read |
| Ref only | A Secret |

Health rules live in one server-side package, keyed by kind: `Ready` and `Synced` for composites and managed resources, `Installed` and `Healthy` for packages, `Established` and `Offered` for definitions, and kind-specific rules for composed Kubernetes kinds, such as Deployment availability. The UI receives states, never conditions to interpret.

### Rollup

- Each node stores whether it is unhealthy itself and how many unhealthy descendants it has.
- A change to a node's own state adds or subtracts one on each ancestor. The cost is the depth of the tree, typically 2 to 4, whatever the size of the graph.
- An edge added or removed moves the subtree's count to or from the new ancestors.
- **Deepest failing descendant** is found on read: from the node, descend only into children whose count is above zero. The cost is the size of the unhealthy part of the subtree.

### Guards

Refs are user data and can be wrong. A composite may reference itself through a chain, or two composites may claim the same resource. The ancestor walk carries a depth limit of 32 and stops at a node it has already visited. A node with two composing parents is counted under both and flagged.

## Consequences

- **The graph is rebuilt on start.** Building it from 50k projections took 36 ms.
- **Trees are served whole or collapsed.** A 2,001-node subtree serialized in 1.6 ms. The server also offers a collapsed form, where same-kind siblings past a threshold become one group node with counts ([ADR-0010](0010-graph-rendering.md)).
- **Parity with `crossplane resource trace`** is tested on the tree shape and node states, not on bytes ([design doc, open questions](../README.md#open-questions-from-the-handoff)).
