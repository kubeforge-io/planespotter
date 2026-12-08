import type { TreeNode } from "./api";

export const NODE_W = 220;
export const NODE_H = 40;
const GAP_X = 56;
const GAP_Y = 8;

export interface Placed {
  id: number; // position in the tree's node list, or -1 for a summary of hidden nodes
  parent: number;
  depth: number;
  x: number;
  y: number;
  node?: TreeNode;
  hidden?: number; // for a summary: how many healthy nodes it stands for
  collapsed?: boolean;
  expandable?: boolean;
}

export interface Layout {
  placed: Placed[];
  width: number;
  height: number;
}

// layout places the visible part of a tree left to right: depth sets the
// column, leaves take consecutive rows, and a parent sits level with its
// first child. A parent centred on its children would be off screen for any
// composite with more resources than fit in a window, which is the common
// case. It is one pass, linear in the nodes shown.
//
// With onlyUnready, healthy nodes that have nothing unready below them are
// folded into one summary node per parent, so a composite with hundreds of
// healthy resources and three broken ones draws as four nodes.
export function layout(nodes: TreeNode[], collapsed: Set<number>, onlyUnready: boolean): Layout {
  const children: number[][] = nodes.map(() => []);
  nodes.forEach((n, i) => n.parent >= 0 && children[n.parent].push(i));
  const quiet = (i: number) => nodes[i].unready === 0 && (nodes[i].state === "healthy" || nodes[i].state === "untracked");

  const placed: Placed[] = [];
  let row = 0;
  let maxDepth = 0;
  const place = (i: number, depth: number): number => {
    maxDepth = Math.max(maxDepth, depth);
    const p: Placed = { id: i, parent: nodes[i].parent, depth, x: depth * (NODE_W + GAP_X), y: 0, node: nodes[i] };
    placed.push(p);
    const kids = children[i];
    p.expandable = kids.length > 0;
    p.collapsed = p.expandable && collapsed.has(i);
    const ys: number[] = [];
    if (!p.collapsed) {
      const shown = onlyUnready ? kids.filter((k) => !quiet(k)) : kids;
      for (const k of shown) ys.push(place(k, depth + 1));
      const folded = kids.length - shown.length;
      if (folded > 0) {
        const hidden = kids.filter(quiet).reduce((n, k) => n + 1 + nodes[k].descendants, 0);
        const y = row++ * (NODE_H + GAP_Y);
        maxDepth = Math.max(maxDepth, depth + 1);
        placed.push({ id: -1, parent: i, depth: depth + 1, x: (depth + 1) * (NODE_W + GAP_X), y, hidden });
        ys.push(y);
      }
    }
    p.y = ys.length ? ys[0] : row++ * (NODE_H + GAP_Y);
    return p.y;
  };
  if (nodes.length) place(0, 0);
  return { placed, width: (maxDepth + 1) * (NODE_W + GAP_X) - GAP_X, height: Math.max(row, 1) * (NODE_H + GAP_Y) - GAP_Y };
}
