# ADR-0010: Graph rendering

Status: proposed, awaiting M0 review. No UI exists yet; only layout time was measured.

## Must hold

Trees of 2,000 nodes render in under 1 s and the main thread stays responsive.

## Scope

**The drawn graph has one job: show which resources inside a composite are not ready.** That is what the Upbound UI's graph was valued for, and it is the job this design optimizes.

- **In scope:** a graph rooted at one composite or claim, showing what it composes and each node's health.
- **Out of scope:** a map of the whole cluster as nodes. Planespotter does not try to draw 100,000 objects at once, and no rendering technology is chosen for that purpose.

The project owner set this scope on 2026-12-07. Their production cluster holds well over 100,000 managed and composite resources.

### Is node count a real problem?

For the job in scope, no. A composite has 8 to 40 composed resources in the common case, and a tree of that size lays out and paints instantly in plain SVG. Even the 2,001-node tree the budget names is 2 ms of layout.

For a whole-cluster map, yes, but not where one might expect:

| One drawing of a whole cluster | |
| --- | --- |
| Nodes | 100,001 |
| Tidy-tree layout | 42 ms |
| JSON payload | 12.2 MiB |
| Drawing height at 44 px per node | 5.2 million px |

Layout is cheap. The payload is heavy but workable. The drawing is the problem: fitted to a screen, each node is a fraction of a pixel, and zoomed in far enough to read, the user sees one composite, which is the rooted view they could have opened directly. A whole-cluster node map costs WebGL-class rendering work and answers no question that the error clusters, the search and the per-composite graph do not answer better.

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
- **Large trees load in full only on request.** A graph that would draw more than 500 nodes opens collapsed, with the unhealthy paths expanded. "Show all 2,001 nodes" is a button behind a warning that states the count. Above 5,000 nodes the button is not offered and the UI points to the tree table, which has no size limit. Both numbers are chart values (`ui.graph.warnAbove`, `ui.graph.maxNodes`).
- **The cluster overview is aggregates, not nodes.** The landing page shows counts by health, kind, namespace and error cluster. Its size depends on the number of groups, never on the number of objects.
- **The relations view is always rooted and bounded.** It shows one node's neighbourhood to a fixed depth, capped at 300 nodes, so ELK's cost stays well under the 264 ms measured for 701 nodes.
- **Layout never runs on the main thread.** Both engines run in a Web Worker and the previous layout stays on screen until the new one arrives.
- **Unhealthy first.** Within a parent, unhealthy children sort before healthy ones and are never folded into a group with healthy ones. The path to the deepest failure is expanded on load.

**Against the 1 s budget:** server time for a 2,001-node subtree is 1.6 ms ([ADR-0006](0006-graph-model-and-health.md)) and tidy-tree layout is 2.2 ms. That leaves almost the entire second for transfer and paint.

## Not measured

Paint time, in any renderer. A spike at the start of M3 draws the 2,001-node tree in SVG and in Canvas in a real browser and sets the SVG-to-Canvas threshold from data. If Canvas at 2,000 nodes does not hold 60 frames per second while panning, WebGL is the fallback; nothing in the server contract changes.

## Consequences

- **dagre is not used.** It is no faster than ELK here, and one layered engine is enough.
- **There is no whole-cluster graph**, with or without a warning. Someone who wants one can raise `ui.graph.maxNodes` and open a large root, but nothing in the design is sized for it.
- **The tree table is the workhorse.** It needs no layout, handles any size through virtualization, and is where root-cause work happens. The drawn graph is for orientation and screenshots.
