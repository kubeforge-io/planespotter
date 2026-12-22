import { useEffect, useMemo, useState } from "react";
import { getObject, getTree, listPath, type Cause, type Condition, type ObjectDetail, type Tree, type TreeNode } from "./api";
import { layout, NODE_H, NODE_W, type Placed } from "./layout";
import { Ago, Bar, Cond, Copy, Counts, Enum, group, Hero, ObjectLink, categoryName, Label, Section, State, Table } from "./parts";
import { Events, Pipeline, Yaml } from "./Raw";
import { useRevision } from "./live";
import { Link, navigate } from "./router";
import { Viewport } from "./Viewport";

type Tab = "composition" | "pipeline" | "yaml" | "events";

// The kinds that run a function pipeline.
const PIPELINED = ["Composition", "CompositionRevision", "Operation", "CronOperation", "WatchOperation"];

// The open tab lives in the address, so a link to an object's YAML is a
// link to its YAML.
function useTab(): [Tab | "", (t: Tab) => void] {
  const read = () => (new URLSearchParams(location.search).get("tab") ?? "") as Tab | "";
  const [tab, setTab] = useState(read);
  return [
    tab,
    (t) => {
      const url = new URL(location.href);
      url.searchParams.set("tab", t);
      history.replaceState(null, "", url);
      setTab(t);
    },
  ];
}

// An object's page reads top to bottom the way it is debugged: what it is
// and whether it is well, why not, what it hangs together with in
// Crossplane, and then the object itself.
export function Detail({ uid }: { uid: string }) {
  const [obj, setObj] = useState<ObjectDetail | null>(null);
  const [tree, setTree] = useState<Tree | null>(null);
  const [error, setError] = useState("");
  const [view, setView] = useState<"graph" | "table">("graph");
  const [onlyUnready, setOnlyUnready] = useState<boolean | null>(null);
  const [collapsed, setCollapsed] = useState<Set<number>>(new Set());
  const [selected, setSelected] = useState(0);
  const [tab, setTab] = useTab();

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
  // The shortest way from "something below is not ready" to which: open
  // the composed resources on what is wrong, with the first failing leaf
  // selected, and bring it on screen.
  const show = (node: number) => {
    setTab("composition");
    setView("table");
    setOnlyUnready(true);
    setSelected(node);
    requestAnimationFrame(() => document.querySelector(".split")?.scrollIntoView({ behavior: "smooth", block: "start" }));
  };
  // The first one worth looking at is the first that says what is wrong;
  // failing that, the first that is not ready at all.
  const causes = tree.causes ?? [];
  const showFirst = () => {
    const leaf = nodes.findIndex((n, i) => i > 0 && bad(n) && n.unready === 0);
    show(causes.length ? causes[0].first : leaf > 0 ? leaf : nodes.findIndex((n, i) => i > 0 && bad(n)));
  };
  // A composite opens on what it composes; anything else on its YAML.
  const hasTree = nodes.length > 1;
  const hasPipeline = obj.category !== "composite" && obj.category !== "claim" && PIPELINED.includes(obj.kind) && obj.apiVersion.includes("crossplane.io/");
  // A composite opens on what it composes, a composition on its pipeline,
  // anything else on its YAML.
  const first = hasTree ? "composition" : hasPipeline ? "pipeline" : "yaml";
  const shown = (tab === "composition" && !hasTree) || (tab === "pipeline" && !hasPipeline) ? first : tab || first;
  const fullName = `${obj.namespace ? `${obj.namespace}/` : ""}${obj.name}`;
  const stale = !!obj.observedGeneration && obj.observedGeneration < obj.generation;

  return (
    <div className="page">
      <nav className="crumbs">
        <Link to="/resources">Resources</Link>
        {[...obj.ancestors].reverse().map((a) => (
          <span key={a.uid}>
            <span className="none">/ </span>
            <ObjectLink o={a} />
          </span>
        ))}
        <span className="none">/</span>
        <span className="here" aria-current="page">
          {obj.kind} <span className="mono">{obj.name}</span>
        </span>
      </nav>
      <Hero
        tone={obj.state === "healthy" || obj.state === "inactive" ? "ok" : obj.state === "unhealthy" ? "bad" : "warn"}
        title={
          <>
            {obj.kind} <span className="mono">{fullName}</span>
          </>
        }
        aside={
          <>
            <State s={obj.state} paused={obj.paused} />
            <Copy text={obj.name} label="Copy name" />
          </>
        }
        sub={
          <div className="facts">
            <Fact k="In Crossplane"><Enum v={categoryName(obj.category)} /></Fact>
            <Fact k="API group"><span className="mono">{group(obj.apiVersion)}</span></Fact>
            <Fact k="Version"><Enum v={obj.apiVersion.split("/").pop()!} /></Fact>
            <Fact k="Scope">{obj.namespace ? <span className="mono">{obj.namespace}</span> : <Enum v="cluster" />}</Fact>
            <Fact k="Created"><Ago t={obj.created} suffix=" ago" /></Fact>
            {obj.updatePolicy === "Manual" && (
              <Fact k="Revision updates"><Enum v="Manual" tone="warn" title="It stays on its composition revision until it is moved by hand" /></Fact>
            )}
            {obj.externalName && <Fact k="External name"><span className="mono">{obj.externalName}</span></Fact>}
          </div>
        }
      >
        {hasTree && (
          <div className="composed">
            <span className="label">Composed resources</span>
            <Bar total={root.descendants} bad={root.unready} />
            <span className="dim">
              {root.unready > 0 ? <><b className="bad">{root.unready.toLocaleString()} not ready</b> of {root.descendants.toLocaleString()}</> : `all ${root.descendants.toLocaleString()} ready`}
            </span>
            {root.unready > 0 && <button className="small" onClick={showFirst}>Show the first one</button>}
          </div>
        )}
      </Hero>
      {error && <p className="error">{error}</p>}

      {obj.state === "deleting" && (
        <p className="banner">
          <strong>Being deleted.</strong>
          {obj.finalizers?.length ? `Waiting on ${obj.finalizers.length === 1 ? "finalizer" : "finalizers"} ${obj.finalizers.join(", ")}` : "No finalizer holds it."}
        </p>
      )}
      {obj.paused && (
        <p className="banner">
          <strong>Paused.</strong>Crossplane is not reconciling this resource; what follows may be out of date.
        </p>
      )}
      {stale && (
        <p className="banner">
          <strong>Not caught up.</strong>The spec is at generation {obj.generation}; its controller has acted on generation {obj.observedGeneration}.
        </p>
      )}

      {hasTree && causes.length > 0 && <Why causes={causes} nodes={nodes} unready={root.unready} onShow={show} />}

      <div className="summary">
        <Section title="Conditions" aside={obj.error ? <Link to={listPath(`error:${obj.error}`)}>Every resource failing this way</Link> : undefined}>
          <Conditions list={obj.conditions} />
        </Section>
        <Related obj={obj} />
      </div>

      <div className="tabs">
        {hasTree && (
          <button className={shown === "composition" ? "on" : ""} onClick={() => setTab("composition")}>
            <Label>Composed resources</Label>
            <span className={`n ${root.unready > 0 ? "bad" : ""}`}>
              {root.unready > 0 ? `${root.unready.toLocaleString()} of ${root.descendants.toLocaleString()} not ready` : root.descendants.toLocaleString()}
            </span>
          </button>
        )}
        {hasPipeline && <button className={shown === "pipeline" ? "on" : ""} onClick={() => setTab("pipeline")}><Label>Pipeline</Label></button>}
        <button className={shown === "yaml" ? "on" : ""} onClick={() => setTab("yaml")}><Label>YAML</Label></button>
        <button className={shown === "events" ? "on" : ""} onClick={() => setTab("events")}><Label>Events</Label></button>
      </div>
      {shown === "pipeline" && <Pipeline uid={uid} resourceVersion={obj.resourceVersion} />}
      {shown === "yaml" && <Yaml uid={uid} resourceVersion={obj.resourceVersion} />}
      {shown === "events" && <Events uid={uid} resourceVersion={obj.resourceVersion} />}
      {shown === "composition" && (
        <section>
          <div className="toolbar">
            <span className="seg">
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
            <div className={`canvas ${view}`}>
              {view === "graph" ? (
                <Graph lay={lay} selected={selected} onSelect={setSelected} onToggle={toggle} onShowAll={() => setOnlyUnready(false)} />
              ) : (
                <TreeTable placed={lay.placed} selected={selected} onSelect={setSelected} onToggle={toggle} onShowAll={() => setOnlyUnready(false)} />
              )}
            </div>
            <aside className="inspect">
              <State s={sel.state} paused={sel.paused} />
              <h3>{sel.kind}</h3>
              <p className="mono">{sel.namespace ? `${sel.namespace}/` : ""}{sel.name}</p>
              <p className="dim">{sel.apiVersion}</p>
              {sel.summary && <p className="why">{sel.summary}</p>}
              {sel.error && <p><Link to={listPath(`error:${sel.error}`)}>Every resource failing this way</Link></p>}
              {sel.conditions && (
                <table>
                  <tbody>
                    {sel.conditions.map((c) => (
                      <tr key={c.type}>
                        <td>{c.type}</td>
                        <td><Cond v={c.status} /></td>
                        <td className="reason dim">{c.reason}</td>
                        <td className="dim"><Ago t={c.lastTransition} /></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              {sel.descendants > 0 && (
                <p className="dim">{sel.unready} of {sel.descendants} below it not ready</p>
              )}
              {sel.uid && sel.uid !== uid && (
                <p>
                  <button onClick={() => navigate(`/o/${sel.uid}`)}>Open</button>{" "}
                  <button onClick={() => navigate(`/o/${sel.uid}?tab=yaml`)}>YAML</button>
                </p>
              )}
            </aside>
          </div>
        </section>
      )}
    </div>
  );
}

// Why says what is behind "not ready". A composite's own conditions rarely
// do: the reasons are on its parts, often the same one many times over, so
// they are grouped here with what can be acted on first.
function Why({ causes, nodes, unready, onShow }: { causes: Cause[]; nodes: TreeNode[]; unready: number; onShow: (node: number) => void }) {
  return (
    <Section title="Why it is not ready" hint={`What its ${unready.toLocaleString()} ${unready === 1 ? "resource that is not ready reports" : "resources that are not ready report"}`}>
      <ul className="causes">
        {causes.map((c) => {
          const first = nodes[c.first];
          return (
            <li key={c.kind + (c.error ?? "")} className={c.kind}>
              <span className="n">{c.count.toLocaleString()} ×</span>
              <span className="what">
                {c.message}
                <span className="eg">
                  {c.count === 1 ? "" : "first: "}{first.kind} <span className="mono">{first.name}</span>
                </span>
              </span>
              <span className="go">
                <button className="small" onClick={() => onShow(c.first)}>Show</button>
                {c.error && <Link to={listPath(`error:${c.error}`)} title="Every resource in the cluster failing this way">Everywhere</Link>}
              </span>
            </li>
          );
        })}
      </ul>
    </Section>
  );
}

// Conditions gives a message the full width under its condition: provider
// errors are long, and a narrow column turns them into a ribbon.
function Conditions({ list }: { list: Condition[] }) {
  if (list.length === 0) return <p className="dim">This kind reports no conditions.</p>;
  return (
    <Table cols={["1.4fr", 92, "3fr", 70]}>
      <thead>
        <tr>
          <th>Type</th>
          <th>Status</th>
          <th>Reason</th>
          <th title="Time since the condition last changed">Since</th>
        </tr>
      </thead>
      {list.map((c) => (
        <tbody key={c.type}>
          <tr className={c.message ? "has-sub" : ""}>
            <td>{c.type}</td>
            <td><Cond v={c.status} /></td>
            <td className="reason" title={c.reason}>{c.reason}</td>
            <td className="dim"><Ago t={c.lastTransition} /></td>
          </tr>
          {c.message && (
            <tr className={`sub ${c.status === "False" ? "bad" : ""}`}>
              <td colSpan={4}>{c.message}</td>
            </tr>
          )}
        </tbody>
      ))}
    </Table>
  );
}

interface ViewProps {
  selected: number;
  onSelect: (i: number) => void;
  onToggle: (i: number) => void;
  onShowAll: () => void;
}

const clip = (s: string, n: number) => (s.length > n ? s.slice(0, n - 1) + "…" : s);
const bad = (n?: TreeNode) => !!n && n.state !== "healthy" && n.state !== "untracked" && n.state !== "inactive";

function Graph({ lay, selected, onSelect, onToggle, onShowAll }: ViewProps & { lay: ReturnType<typeof layout> }) {
  const at = new Map<number, Placed>();
  lay.placed.forEach((p) => p.id >= 0 && at.set(p.id, p));
  const pad = 12;
  // The graph exists to find what is not ready, so it can walk to each in turn.
  const unready = lay.placed.filter((p) => p.id > 0 && bad(p.node));
  const [focus, setFocus] = useState<{ x: number; y: number; seq: number } | undefined>();
  const [turn, setTurn] = useState(-1);
  const next = () => {
    const i = (turn + 1) % unready.length, p = unready[i];
    setTurn(i);
    onSelect(p.id);
    setFocus({ x: p.x + pad + NODE_W / 2, y: p.y + pad + NODE_H / 2, seq: (focus?.seq ?? 0) + 1 });
  };
  return (
    <Viewport
      width={lay.width + pad * 2}
      height={lay.height + pad * 2}
      label="Resource graph"
      focus={focus}
      marks={lay.placed.map((p) => ({ x: p.x + pad, y: p.y + pad, w: NODE_W, h: NODE_H, cls: p.node ? p.node.state : "folded" }))}
      tools={
        unready.length > 0 && (
          <button onClick={next} title="Move to the next resource that is not ready">
            Next not ready
            {/* Room for "3 of 3" from the start, so the button does not grow
                away from the pointer the first time it is used. */}
            <span className="turn" style={{ minWidth: `${2 * String(unready.length).length + 5}ch` }}>{turn >= 0 ? ` · ${turn + 1} of ${unready.length}` : ` · ${unready.length}`}</span>
          </button>
        )
      }
    >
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
              <text className="name" x={14} y={32}>{clip(n.name, 28)}</text>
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
    </Viewport>
  );
}

function TreeTable({ placed, selected, onSelect, onToggle, onShowAll }: ViewProps & { placed: Placed[] }) {
  return (
    <Table className="click" cols={["3fr", 116, 86, 78, "2fr"]}>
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
              <td style={indent} title={`${n.kind} ${n.name}`}>
                <button className="caret" disabled={!p.expandable} onClick={(e) => { e.stopPropagation(); onToggle(p.id); }}>
                  {p.expandable ? (p.collapsed ? "▸" : "▾") : "·"}
                </button>
                <span className="dim">{n.kind}</span> <span className="mono">{n.name}</span>
                {n.unready > 0 && <span className="pill">{n.unready}</span>}
              </td>
              <td><State s={n.state} paused={n.paused} /></td>
              <td><Cond v={n.synced} /></td>
              <td><Cond v={n.ready} /></td>
              <td className="msg" title={n.summary}>{n.summary}</td>
            </tr>
          );
        })}
      </tbody>
    </Table>
  );
}

// Related places the object in Crossplane's model: what defines it, what
// it was made from, what it depends on, what depends on it.
function Related({ obj }: { obj: ObjectDetail }) {
  const facts: [string, string][] = [];
  if (obj.package) facts.push(["Package", obj.package]);
  if (obj.related.length === 0 && obj.links.length === 0 && facts.length === 0) return null;
  return (
    <Section title="In Crossplane" hint="What this object hangs together with">
      <dl className="kv">
        {obj.related.map((r, i) => (
          <Pair key={`r${i}`} k={r.label}>
            {r.object ? <ObjectLink o={r.object} /> : <span className="mono">{r.text}</span>}
            {r.note && <span className="note">{r.note}</span>}
          </Pair>
        ))}
        {obj.links.map((l) => (
          <Pair key={l.label} k={l.label}>
            <Counts c={l} q={l.query} />
          </Pair>
        ))}
        {facts.map(([k, v]) => (
          <Pair key={k} k={k}>
            <span className="mono">{v}</span>
          </Pair>
        ))}
      </dl>
    </Section>
  );
}

function Fact({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <span>
      <span className="label">{k}</span>
      {children}
    </span>
  );
}

function Pair({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <>
      <dt>{k}</dt>
      <dd>{children}</dd>
    </>
  );
}
