# ADR-0010: Graph rendering

Status: proposed, awaiting M0 review. No UI exists yet; only layout time was measured.

## Must hold

Trees of 2,000 nodes render in under 1 s and the main thread stays responsive.

## Measured: layout time

The tree is the one the budget is stated for: a root, 50 child composites and 39 leaves under each, 2,001 nodes. "Collapsed" is the same tree with same-kind siblings past 12 folded into one group node, 701 nodes. Median of five runs in Node 22, whose JavaScript engine is the one Chrome uses (`measurements/layout.json`, script in `hack/bench/layout`).

| Layout engine | Full tree, 2,001 nodes (ms) | Collapsed, 701 nodes (ms) |
| --- | --- | --- |
| ELK layered | 1,209 | 264 |
| ELK mrtree | 859 | 188 |
| dagre | 1,381 | 192 |
| d3-hierarchy tidy tree | 2.2 | 0.5 |

The general-purpose engines take 0.9 to 1.4 s on the full tree, which is the whole budget or more before anything is drawn. A tidy-tree algorithm is about 500 times faster, because a composition tree is a tree and does not need crossing minimization.

## Decision

**Three views, each with the cheapest layout that is correct for it.**

| View | Shows | Layout | Renderer |
| --- | --- | --- | --- |
| Tree (default) | A composite and everything under it, as an indented, expandable table | None; rows are virtualized | DOM |
| Graph | The same tree, drawn | Tidy tree, in a Web Worker | SVG up to 300 visible nodes, Canvas above |
| Relations | A node with its cross edges: Usages, ProviderConfig, package dependencies | ELK layered, in a Web Worker | SVG |

- **The server collapses.** Same-kind siblings past a threshold (12 by default) arrive as one group node with a count and a health summary. Expanding a group fetches its members. The browser never receives a payload it should not draw.
- **The relations view is always rooted and bounded.** It shows one node's neighbourhood to a fixed depth, capped at 300 nodes, so ELK's cost stays well under the 264 ms measured for 701 nodes.
- **Layout never runs on the main thread.** Both engines run in a Web Worker and the previous layout stays on screen until the new one arrives.
- **Unhealthy first.** Within a parent, unhealthy children sort before healthy ones and are never folded into a group with healthy ones. The path to the deepest failure is expanded on load.

**Against the 1 s budget:** server time for a 2,001-node subtree is 1.6 ms ([ADR-0006](0006-graph-model-and-health.md)) and tidy-tree layout is 2.2 ms. That leaves almost the entire second for transfer and paint.

## Not measured

Paint time, in any renderer. A spike at the start of M3 draws the 2,001-node tree in SVG and in Canvas in a real browser and sets the SVG-to-Canvas threshold from data. If Canvas at 2,000 nodes does not hold 60 frames per second while panning, WebGL is the fallback; nothing in the server contract changes.

## Consequences

- **dagre is not used.** It is no faster than ELK here, and one layered engine is enough.
- **The tree table is the workhorse.** It needs no layout, handles any size through virtualization, and is where root-cause work happens. The drawn graph is for orientation and screenshots.
