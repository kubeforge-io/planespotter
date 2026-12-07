// Times three layout engines on the tree the tree-view budget is stated for:
// a root with 50 child composites of 39 leaves each, 2,001 nodes. It also
// times the same tree with same-kind siblings collapsed, which is what the
// UI would lay out by default. Node's V8 is the engine Chrome runs, so the
// numbers transfer to a Web Worker within a small factor.
//
//   npm install && node layout.mjs [out.json]
import { writeFileSync } from 'node:fs';
import ELK from 'elkjs/lib/elk.bundled.js';
import dagre from '@dagrejs/dagre';
import { hierarchy, tree } from 'd3-hierarchy';

const W = 180, H = 44;

function bigTree(children, leaves) {
  const root = { id: 'root', children: [] };
  for (let c = 0; c < children; c++) {
    const xr = { id: `xr${c}`, children: [] };
    for (let l = 0; l < leaves; l++) xr.children.push({ id: `xr${c}-mr${l}` });
    root.children.push(xr);
  }
  return root;
}

function flatten(root) {
  const nodes = [], edges = [];
  (function walk(n) {
    nodes.push(n.id);
    for (const c of n.children ?? []) { edges.push([n.id, c.id]); walk(c); }
  })(root);
  return { nodes, edges };
}

async function median(fn, runs = 5) {
  const t = [];
  for (let i = 0; i < runs; i++) {
    const s = performance.now();
    await fn();
    t.push(performance.now() - s);
  }
  return Math.round(t.sort((a, b) => a - b)[Math.floor(runs / 2)] * 10) / 10;
}

async function measure(root) {
  const { nodes, edges } = flatten(root);
  const elk = new ELK();
  const elkGraph = (algorithm) => ({
    id: 'g',
    layoutOptions: { 'elk.algorithm': algorithm, 'elk.direction': 'RIGHT' },
    children: nodes.map((id) => ({ id, width: W, height: H })),
    edges: edges.map(([s, t], i) => ({ id: `e${i}`, sources: [s], targets: [t] })),
  });
  return {
    nodes: nodes.length,
    elk_layered_ms: await median(() => elk.layout(elkGraph('layered'))),
    elk_mrtree_ms: await median(() => elk.layout(elkGraph('mrtree'))),
    dagre_ms: await median(() => {
      const g = new dagre.graphlib.Graph().setGraph({ rankdir: 'LR' }).setDefaultEdgeLabel(() => ({}));
      for (const id of nodes) g.setNode(id, { width: W, height: H });
      for (const [s, t] of edges) g.setEdge(s, t);
      dagre.layout(g);
    }),
    d3_tidy_tree_ms: await median(() => tree().nodeSize([H + 8, W + 60])(hierarchy(root))),
  };
}

const result = {
  // Every node drawn.
  full_tree: await measure(bigTree(50, 39)),
  // Same-kind siblings past a threshold of 12 collapsed into one group node:
  // each composite shows 12 leaves and one "27 more" node.
  collapsed_tree: await measure(bigTree(50, 13)),
};
console.log(JSON.stringify(result, null, 2));
if (process.argv[2]) writeFileSync(process.argv[2], JSON.stringify(result, null, 2) + '\n');
