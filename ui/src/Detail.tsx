import { useEffect, useMemo, useState } from "react";
import { getObject, getTree, type Condition, type ObjectDetail, type Tree, type TreeNode } from "./api";
import { layout, NODE_H, NODE_W, type Placed } from "./layout";
import { listPath } from "./api";
import { age } from "./List";
import { CountLink, ObjectLink } from "./parts";
import { Events, Yaml } from "./Raw";
import { useRevision } from "./live";
import { Link, navigate } from "./router";

export function Detail({ uid }: { uid: string }) {
  const [obj, setObj] = useState<ObjectDetail | null>(null);
  const [tree, setTree] = useState<Tree | null>(null);
  const [error, setError] = useState("");
  const [view, setView] = useState<"graph" | "table">("graph");
  const [onlyUnready, setOnlyUnready] = useState<boolean | null>(null);
  const [collapsed, setCollapsed] = useState<Set<number>>(new Set());
  const [selected, setSelected] = useState(0);
  const [tab, setTab] = useState<"" | "composition" | "yaml" | "events">("");

  const rev = useRevision();
  useEffect(() => {
    const ctl = new AbortController();
    Promise.all([getObject(uid, ctl.signal), getTree(uid, ctl.signal)])
      .then(([o, t]) => {
        setObj(o);
        setTree(t);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [uid, rev]);

  const nodes = tree?.nodes ?? [];
  const big = tree ? nodes.length > tree.warnAbove : false;
  // A large tree opens showing only what is wrong.
  const filter = onlyUnready ?? big;
  const lay = useMemo(() => layout(nodes, collapsed, filter), [nodes, collapsed, filter]);

  if (error && !obj) return <p className="error">{error}</p>;
  if (!obj || !tree) return <p className="empty">Loading</p>;

  const root = nodes[0];
  const toggle = (i: number) =>
    setCollapsed((c) => {
      const n = new Set(c);
      if (!n.delete(i)) n.add(i);
      return n;
    });
  const sel = nodes[selected] ?? root;
  // A composite opens on what it composes; anything else on its YAML.
  const hasTree = nodes.length > 1;
  const shown = tab || (hasTree ? "composition" : "yaml");

  return (
    <div className="detail">
      <nav className="crumbs">
        <Link to="/resources">All resources</Link>
        {[...obj.ancestors].reverse().map((a) => (
          <span key={a.uid}>
            {" / "}
            <Link to={`/o/${a.uid}`}>
              <span className={`dot ${a.state}`} />
              {a.kind} {a.name}
            </Link>
          </span>
        ))}
      </nav>
      <div className="title">
        <span className={`state ${obj.state}`}>{obj.state}</span>
        <h2>
          {obj.kind} <span className="name">{obj.namespace ? `${obj.namespace}/` : ""}{obj.name}</span>
        </h2>
        <span className="dim">{obj.apiVersion} · {obj.role} · {age(obj.created)} old</span>
      </div>
      {error && <p className="error">{error}</p>}
      <dl className="facts">
        {obj.composition && <Fact k="Composition" v={obj.composition} />}
        {obj.revision && <Fact k="Revision" v={obj.revision} />}
        {obj.providerConfig && <Fact k="Provider config" v={obj.providerConfig} />}
        {obj.externalName && <Fact k="External name" v={obj.externalName} />}
        {obj.package && <Fact k="Package" v={obj.package} />}
        {obj.paused && <Fact k="Paused" v="yes, Crossplane is not reconciling it" />}
      </dl>
      <Conditions list={obj.conditions} />
      <Related obj={obj} />

      <div className="pagetabs tabs">
        {hasTree && <button className={shown === "composition" ? "on" : ""} onClick={() => setTab("composition")}>Composed resources</button>}
        <button className={shown === "yaml" ? "on" : ""} onClick={() => setTab("yaml")}>YAML</button>
        <button className={shown === "events" ? "on" : ""} onClick={() => setTab("events")}>Events</button>
      </div>
      {shown === "yaml" && <Yaml uid={uid} resourceVersion={obj.resourceVersion} />}
      {shown === "events" && <Events uid={uid} resourceVersion={obj.resourceVersion} />}
      {shown === "composition" && (
        <section className="tree">
          <div className="toolbar">
            <strong>
              {root.unready > 0 ? `${root.unready.toLocaleString()} of ${root.descendants.toLocaleString()} resources not ready` : `All ${root.descendants.toLocaleString()} resources ready`}
            </strong>
            <span className="tabs">
              <button className={view === "graph" ? "on" : ""} onClick={() => setView("graph")}>Graph</button>
              <button className={view === "table" ? "on" : ""} onClick={() => setView("table")}>Tree</button>
            </span>
            <label>
              <input type="checkbox" checked={filter} onChange={(e) => setOnlyUnready(e.target.checked)} /> Only not ready
            </label>
            {big && !filter && <span className="warn">Drawing all {nodes.length.toLocaleString()} nodes. This can be slow.</span>}
            {tree.truncated && (
              <span className="warn">
                This tree has more than {tree.maxNodes.toLocaleString()} nodes; the rest are not drawn. Use the list to reach them.
              </span>
            )}
          </div>
          <div className="split">
            <div className="canvas">
              {view === "graph" ? (
                <Graph lay={lay} selected={selected} onSelect={setSelected} onToggle={toggle} onShowAll={() => setOnlyUnready(false)} />
              ) : (
                <TreeTable placed={lay.placed} selected={selected} onSelect={setSelected} onToggle={toggle} onShowAll={() => setOnlyUnready(false)} />
              )}
            </div>
            <aside className="inspect">
              <h3>
                <span className={`state ${sel.state}`}>{sel.state}</span> {sel.kind}
              </h3>
              <p className="name">{sel.namespace ? `${sel.namespace}/` : ""}{sel.name}</p>
              <p className="dim">{sel.apiVersion}</p>
              {sel.summary && <p className="summary">{sel.summary}</p>}
              {sel.error && <p><Link to={listPath(`error:${sel.error}`)}>Every resource failing this way</Link></p>}
              {sel.conditions && <Conditions list={sel.conditions} compact />}
              {sel.descendants > 0 && (
                <p className="dim">{sel.unready} of {sel.descendants} below it not ready</p>
              )}
              {sel.uid && sel.uid !== uid && (
                <button onClick={() => navigate(`/o/${sel.uid}`)}>Open this resource</button>
              )}
            </aside>
          </div>
        </section>
      )}
    </div>
  );
}

function Fact({ k, v }: { k: string; v: string }) {
  return (
    <div>
      <dt>{k}</dt>
      <dd>{v}</dd>
    </div>
  );
}

function Conditions({ list, compact }: { list: Condition[]; compact?: boolean }) {
  if (list.length === 0) return <p className="dim">No conditions reported.</p>;
  return (
    <table className={`conditions ${compact ? "compact" : ""}`}>
      {!compact && (
        <thead>
          <tr>
            <th>Condition</th>
            <th>Status</th>
            <th>Reason</th>
            <th>Message</th>
            <th>Since</th>
          </tr>
        </thead>
      )}
      <tbody>
        {list.map((c) => (
          <tr key={c.type}>
            <td>{c.type}</td>
            <td className={`cond ${c.status}`}>{c.status}</td>
            <td>{c.reason}</td>
            {!compact && <td className="wrap">{c.message}</td>}
            <td>{c.lastTransition ? age(c.lastTransition) : ""}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

interface ViewProps {
  selected: number;
  onSelect: (i: number) => void;
  onToggle: (i: number) => void;
  onShowAll: () => void;
}

const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + "…" : s);
const bad = (n?: TreeNode) => !!n && n.state !== "healthy" && n.state !== "untracked";

function Graph({ lay, selected, onSelect, onToggle, onShowAll }: ViewProps & { lay: ReturnType<typeof layout> }) {
  const at = new Map<number, Placed>();
  lay.placed.forEach((p) => p.id >= 0 && at.set(p.id, p));
  const pad = 12;
  return (
    <svg width={lay.width + pad * 2} height={lay.height + pad * 2} role="img" aria-label="Resource graph">
      <g transform={`translate(${pad},${pad})`}>
        {/* Edges to healthy nodes first, so a red trunk is never painted over. */}
        {[false, true].map((pass) => lay.placed.map((p, i) => {
          const from = at.get(p.parent);
          if (!from) return null;
          const x1 = from.x + NODE_W, y1 = from.y + NODE_H / 2, x2 = p.x, y2 = p.y + NODE_H / 2, mx = (x1 + x2) / 2;
          const hot = bad(p.node) || (p.node?.unready ?? 0) > 0;
          if (hot !== pass) return null;
          return <path key={`e${i}`} className={`edge ${hot ? "hot" : ""}`} d={y1 === y2 ? `M${x1},${y1} H${x2}` : `M${mx},${y1} V${y2 - 6} Q${mx},${y2} ${mx + 6},${y2} H${x2}`} />;
        }))}
        {lay.placed.map((p, i) => {
          if (!p.node) {
            return (
              <g key={`h${i}`} className="node folded" transform={`translate(${p.x},${p.y})`} onClick={onShowAll}>
                <title>Show them</title>
                <rect width={NODE_W} height={NODE_H} rx={4} />
                <text x={12} y={25}>{p.hidden!.toLocaleString()} ready, hidden</text>
              </g>
            );
          }
          const n = p.node;
          return (
            <g key={p.id} className={`node ${n.state} ${p.id === selected ? "sel" : ""}`} transform={`translate(${p.x},${p.y})`} onClick={() => onSelect(p.id)}>
              <title>{`${n.kind} ${n.name}\n${n.state}${n.summary ? `: ${n.summary}` : ""}`}</title>
              <rect className="box" width={NODE_W} height={NODE_H} rx={4} />
              <rect className="stripe" width={5} height={NODE_H} rx={2} />
              <text className="kind" x={14} y={16}>{clip(n.kind, 26)}{n.unready > 0 ? `  · ${n.unready} not ready` : ""}</text>
              <text className="label" x={14} y={32}>{clip(n.name, 28)}</text>
              {p.expandable && (
                <g className="toggle" transform={`translate(${NODE_W - 18},${NODE_H / 2})`} onClick={(e) => { e.stopPropagation(); onToggle(p.id); }}>
                  <circle r={8} />
                  <text y={4} textAnchor="middle">{p.collapsed ? "+" : "−"}</text>
                </g>
              )}
            </g>
          );
        })}
      </g>
    </svg>
  );
}

function TreeTable({ placed, selected, onSelect, onToggle, onShowAll }: ViewProps & { placed: Placed[] }) {
  return (
    <table className="treetable">
      <thead>
        <tr>
          <th>Resource</th>
          <th>State</th>
          <th>Synced</th>
          <th>Ready</th>
          <th>Message</th>
        </tr>
      </thead>
      <tbody>
        {placed.map((p, i) => {
          const indent = { paddingLeft: 8 + p.depth * 18 };
          if (!p.node) {
            return (
              <tr key={`h${i}`} className="folded" onClick={onShowAll}>
                <td style={indent} colSpan={5}>{p.hidden!.toLocaleString()} ready, hidden. Show them</td>
              </tr>
            );
          }
          const n = p.node;
          return (
            <tr key={p.id} className={p.id === selected ? "sel" : ""} onClick={() => onSelect(p.id)}>
              <td style={indent}>
                <button className="caret" disabled={!p.expandable} onClick={(e) => { e.stopPropagation(); onToggle(p.id); }}>
                  {p.expandable ? (p.collapsed ? "▸" : "▾") : "·"}
                </button>
                <span className="dim">{n.kind}</span> <span className="name">{n.name}</span>
                {n.unready > 0 && <span className="pill">{n.unready}</span>}
              </td>
              <td><span className={`state ${n.state}`}>{n.state}</span></td>
              <td className={`cond ${n.synced}`}>{n.synced}</td>
              <td className={`cond ${n.ready}`}>{n.ready}</td>
              <td className="msg" title={n.summary}>{n.summary}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

// Related places the object in Crossplane's model: what defines it, what
// it was made from, what it depends on, what depends on it.
function Related({ obj }: { obj: ObjectDetail }) {
  if (obj.related.length === 0 && obj.links.length === 0) return null;
  return (
    <section className="related">
      <table className="auto">
        <tbody>
          {obj.related.map((r, i) => (
            <tr key={`r${i}`}>
              <th>{r.label}</th>
              <td>{r.object ? <ObjectLink o={r.object} /> : <span className="name">{r.text}</span>}</td>
              <td className="dim">{r.note}</td>
            </tr>
          ))}
          {obj.links.map((l) => (
            <tr key={l.label}>
              <th>{l.label}</th>
              <td><CountLink c={l} q={l.query} /></td>
              <td />
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}
