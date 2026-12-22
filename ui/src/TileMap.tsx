import { useEffect, useRef, useState } from "react";
import { listPath, notReady, WORKLOAD as SCOPE, type Page } from "./api";
import { Link } from "./router";

// useWidth is how wide an element is, kept up as the window changes.
export function useWidth<T extends HTMLElement>(): [React.RefObject<T | null>, number] {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current!;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width];
}

export const GROUPS = ["provider", "kind", "api", "namespace"] as const;
export type Group = (typeof GROUPS)[number];
const WORD: Record<Group, [string, string, string]> = {
  provider: ["Provider", "provider", "providers"],
  kind: ["Kind", "kind", "kinds"],
  api: ["API", "API", "APIs"],
  namespace: ["Namespace", "namespace", "namespaces"],
};

// Item is one tile: something resources can be grouped by, how many it
// has, how many of those are not ready, and the filter that lists them.
export interface Item {
  name: string;
  sub?: string;
  full: string;
  total: number;
  unready: number;
  query: string;
  fold?: number;
}

// The kinds a platform team cares about on this map: what Crossplane makes,
// not what it is made of.
const WORKLOAD = ["managed", "composite", "claim", "composed"];

// itemsOf reads the tiles of one grouping out of the counts of the
// workload. Nothing is asked of the server that the lists do not already ask.
function itemsOf(by: Group, page: Page): Item[] {
  const facet = by === "provider" ? "provider" : by === "namespace" ? "namespace" : "kind";
  const out: Item[] = [];
  for (const [value, total] of Object.entries(page.facets[facet] ?? {})) {
    const unready = page.unready[facet]?.[value] ?? 0;
    if (value === "" || total === 0) continue;
    if (by === "provider") out.push({ name: value.replace(/^provider-/, ""), full: value, total, unready, query: `category:managed provider:${value}` });
    else if (by === "namespace") out.push({ name: value, full: value, total, unready, query: `${SCOPE} ns:${value}` });
    else {
      // "category/Kind.group"
      const cut = value.indexOf("/");
      const category = value.slice(0, cut), kind = value.slice(cut + 1);
      if (by === "api" ? category !== "composite" : !WORKLOAD.includes(category)) continue;
      const dot = kind.indexOf(".");
      out.push({ name: dot < 0 ? kind : kind.slice(0, dot), sub: dot < 0 ? "" : kind.slice(dot + 1), full: kind, total, unready, query: `kind:${kind}` });
    }
  }
  return out.sort((a, b) => b.total - a.total || a.full.localeCompare(b.full));
}

// MAX is how many tiles the map draws, however large the cluster. What does
// not get one is added up in a last tile.
const MAX = 24;
const REST: Record<Group, string> = { provider: "category:managed", kind: SCOPE, api: "category:composite", namespace: SCOPE };

// budget keeps MAX tiles: first whatever has something not ready, so a
// failure is never folded away while there is room, then the largest.
function budget(items: Item[], by: Group, max = MAX): Item[] {
  if (items.length <= max) return items;
  const keep = [...items.filter((i) => i.unready > 0), ...items.filter((i) => i.unready === 0)].slice(0, max - 1);
  const rest = items.filter((i) => !keep.includes(i));
  const sum = (f: (i: Item) => number) => rest.reduce((n, i) => n + f(i), 0);
  return [...keep, { name: `${rest.length} more`, full: `${rest.length} more ${WORD[by][2]}`, total: sum((i) => i.total), unready: sum((i) => i.unready), query: REST[by], fold: rest.length }];
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

// squarify lays weights out as rectangles as near to square as they go,
// largest first, filling w by h. It is the usual treemap layout.
function squarify(weights: number[], w: number, h: number): Rect[] {
  const order = weights.map((v, i) => ({ v, i })).filter((x) => x.v > 0).sort((a, b) => b.v - a.v);
  const out: Rect[] = weights.map(() => ({ x: 0, y: 0, w: 0, h: 0 }));
  let left = order.reduce((n, x) => n + x.v, 0);
  let x = 0, y = 0;
  const worst = (row: number[], side: number, scale: number) => {
    const s = row.reduce((a, b) => a + b, 0) * scale;
    return Math.max(...row.map((v) => Math.max((side * side * v * scale) / (s * s), (s * s) / (side * side * v * scale))));
  };
  for (let at = 0; at < order.length && w > 0 && h > 0; ) {
    const scale = (w * h) / left, side = Math.min(w, h);
    const row = [order[at].v];
    let end = at + 1;
    while (end < order.length && worst([...row, order[end].v], side, scale) <= worst(row, side, scale)) row.push(order[end++].v);
    const sum = row.reduce((a, b) => a + b, 0), thick = (sum * scale) / side;
    let off = 0;
    for (let k = at; k < end; k++) {
      const len = (order[k].v * scale) / thick;
      out[order[k].i] = w >= h ? { x, y: y + off, w: thick, h: len } : { x: x + off, y, w: len, h: thick };
      off += len;
    }
    if (w >= h) { x += thick; w -= thick; } else { y += thick; h -= thick; }
    left -= sum;
    at = end;
  }
  return out;
}

const tone = (i: Item) => {
  const share = i.total ? i.unready / i.total : 0;
  return i.unready === 0 ? (i.fold ? "fold" : "s0") : share < 0.03 ? "s1" : share < 0.1 ? "s2" : "s3";
};
const HEIGHT = 300;

// TileMap draws what runs as tiles: one per provider, kind, API or
// namespace. A tile's area is how many resources it has, its colour the
// share of them that is not ready, and selecting it lists them. It reads
// the same when everything is well, which is when it shows what the cluster
// is made of.
export function TileMap({ page, by, onBy }: { page: Page; by: Group; onBy: (g: Group) => void }) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const [over, setOver] = useState(-1);
  const all = itemsOf(by, page);
  const tiles = budget(all, by);
  const total = tiles.reduce((n, i) => n + i.total, 0);
  // No tile is smaller than one that holds its name, which takes a larger
  // share of the map the fewer tiles there are, and the tile of what is
  // left over does not get to crowd out the rest.
  const floor = total * Math.max(0.014, Math.min(0.08, 0.4 / Math.max(1, tiles.length)));
  const rects = width ? squarify(tiles.map((i) => (i.fold ? Math.min(Math.max(i.total, floor), total * 0.05) : Math.max(i.total, floor))), width, HEIGHT) : [];
  const to = (i: Item) => (i.unready > 0 ? notReady(i.query) : listPath(i.query));
  const hit = over >= 0 && over < tiles.length ? { i: tiles[over], r: rects[over] } : null;
  return (
    <section className="panel map">
      <header className="sechead">
        <h3>What is running</h3>
        {/* Before the count: that changes with the grouping, and would push
            the buttons away from under the pointer that chose it. */}
        <span className="seg" role="group" aria-label="Group by">
          {GROUPS.map((g) => (
            <button key={g} type="button" className={g === by ? "on" : ""} aria-pressed={g === by} onClick={() => onBy(g)}>{WORD[g][0]}</button>
          ))}
        </span>
        <span className="hint">{all.length.toLocaleString()} {WORD[by][all.length === 1 ? 1 : 2]}</span>
        <span className="aside key">
          Not ready: <i className="s0" />none <i className="s1" />under 3% <i className="s2" />under 10% <i className="s3" />more
        </span>
      </header>
      <div className="tilemap" ref={ref} onMouseLeave={() => setOver(-1)}>
        {tiles.length === 0 && <p className="nothing">The cluster has nothing to group by {WORD[by][1]}.</p>}
        {rects.length === tiles.length && tiles.map((i, n) => {
          const r = rects[n];
          return (
            <Link
              key={i.full}
              to={to(i)}
              className={`cell ${tone(i)}`}
              style={{ left: r.x, top: r.y, width: Math.max(0, r.w - 3), height: Math.max(0, r.h - 3) }}
              onMouseEnter={() => setOver(n)}
              onFocus={() => setOver(n)}
              onBlur={() => setOver(-1)}
              aria-label={`${i.full}: ${i.total.toLocaleString()} resources, ${i.unready.toLocaleString()} not ready`}
            >
              <span className="k">{i.name}</span>
              {i.sub && r.h > 62 && r.w > 90 && <span className="sub">{i.sub}</span>}
              {r.h > 44 && (
                <span className="c">
                  {i.total.toLocaleString()}
                  {i.unready > 0 && <> · <b>{i.unready.toLocaleString()}{r.w > 170 ? " not ready" : ""}</b></>}
                </span>
              )}
            </Link>
          );
        })}
        {hit && hit.r && (
          <div className="tip" role="status" style={{ left: Math.max(0, Math.min(hit.r.x + 16, width - 290)), top: hit.r.y + 170 > HEIGHT ? Math.max(0, hit.r.y - 96) : hit.r.y + Math.min(hit.r.h, 70) }}>
            <b>{hit.i.fold ? hit.i.full : by === "provider" ? hit.i.full : hit.i.name}</b> {hit.i.sub && <span className="mono">{hit.i.sub}</span>}
            <br />
            {hit.i.total.toLocaleString()} {hit.i.total === 1 ? "resource" : "resources"}
            <br />
            {hit.i.unready > 0 ? (
              <>
                <b className="bad">{hit.i.unready.toLocaleString()} not ready</b> · {Math.max(1, Math.round((100 * hit.i.unready) / hit.i.total))}%
                <br />
                <span className="go">Select to list {hit.i.unready === 1 ? "the one that is" : `the ${hit.i.unready.toLocaleString()} that are`} not ready</span>
              </>
            ) : (
              <>
                all ready
                <br />
                <span className="go">Select to list them</span>
              </>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
