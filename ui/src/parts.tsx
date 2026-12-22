import { useEffect, useRef, useState, type ReactNode } from "react";
import type { Count, Row } from "./api";
import { listPath, notReady } from "./api";
import { Link, navigate } from "./router";

// The pieces every page is made of. A thing looks the same wherever it
// appears: a state is always a dot and a word, a count is always a total
// and how many of it are not ready, a time is always relative with the
// exact moment on hover.

// State: the dot always carries the colour; the word is loud only when
// something is wrong, so a page of healthy rows stays quiet and the one
// unhealthy row is what the eye lands on.
export function State({ s, paused }: { s: string; paused?: boolean }) {
  return (
    <span className={`st ${s}`}>
      <i />
      {s}
      {paused && <span className="tag">paused</span>}
    </span>
  );
}

// Enum marks a value as one of a fixed set the API defines, such as True,
// Namespaced or Warning, apart from names and from prose. Only a value that
// signals a problem is filled with colour.
export function Enum({ v, tone = "neutral", title }: { v: string; tone?: "neutral" | "plain" | "bad" | "warn"; title?: string }) {
  return <span className={`enum ${tone}`} title={title}>{v}</span>;
}

// Cond is a condition's status. In Crossplane every condition is phrased so
// that True is the good answer.
export const Cond = ({ v }: { v: string }) =>
  v ? <Enum v={v} tone={v === "True" ? "neutral" : v === "False" ? "bad" : "warn"} /> : <span className="none">–</span>;

// Bar is one whole split into what is ready and what is not. Its length
// is the whole against the largest in its list, so a column of bars shows
// both how much there is and how much of it is unwell. The figures are
// always written beside it; the bar is for comparing rows at a glance.
export function Bar({ total, bad, scale = total }: { total: number; bad: number; scale?: number }) {
  const label = `${(total - bad).toLocaleString()} ready, ${bad.toLocaleString()} not ready`;
  return (
    <span className="bar" role="img" aria-label={label} title={label}>
      <span className="whole" style={{ width: `${scale > 0 ? Math.max(2, (total / scale) * 100) : 0}%` }}>
        {total - bad > 0 && <i className="good" style={{ flexGrow: total - bad }} />}
        {bad > 0 && <i className="bad" style={{ flexGrow: bad }} />}
      </span>
    </span>
  );
}

// Num is a figure that can change while it is being read: after a click,
// or because the cluster changed. Its digits are all one width, so a new
// value takes the room the old one had, and when the value changes it is
// marked where it stands for a moment. That mark is what says "this
// changed"; nothing has to move to say it.
export function Num({ n }: { n: number }) {
  const el = useRef<HTMLSpanElement>(null);
  const was = useRef(n);
  useEffect(() => {
    if (was.current === n) return;
    was.current = n;
    const tint = "color-mix(in srgb, currentColor 26%, transparent)";
    el.current?.animate?.(
      [
        { backgroundColor: tint, boxShadow: `0 0 0 3px ${tint}` },
        { backgroundColor: tint, boxShadow: `0 0 0 3px ${tint}`, offset: 0.35 },
        { backgroundColor: "transparent", boxShadow: "0 0 0 3px transparent" },
      ],
      { duration: 1600, easing: "ease-out" },
    );
  }, [n]);
  return <span ref={el} className="figs">{n.toLocaleString()}</span>;
}

// Label is the name on a tab. The chosen tab is bold, and bold is wider, so
// the name always takes the room its bold spelling needs: choosing a tab
// does not push the ones beside it.
export const Label = ({ children }: { children: string }) => <span className="lbl" data-label={children}>{children}</span>;

export function Section({ title, hint, aside, children }: { title: ReactNode; hint?: ReactNode; aside?: ReactNode; children: ReactNode }) {
  return (
    <section>
      <header className="sechead">
        <h3>{title}</h3>
        {hint && <span className="hint">{hint}</span>}
        {aside && <span className="aside">{aside}</span>}
      </header>
      {children}
    </section>
  );
}

export function ago(t: number): string {
  if (!t) return "";
  const s = Math.max(0, Date.now() / 1000 - t);
  if (s < 120) return `${Math.floor(s)}s`;
  if (s < 7200) return `${Math.floor(s / 60)}m`;
  if (s < 172800) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

export function Ago({ t, suffix = "" }: { t?: number; suffix?: string }) {
  if (!t) return <span className="none">–</span>;
  return <time title={new Date(t * 1000).toLocaleString()}>{ago(t)}{suffix}</time>;
}

export const group = (apiVersion: string) => (apiVersion.includes("/") ? apiVersion.slice(0, apiVersion.indexOf("/")) : "core");

// Crossplane's own grouping of what a cluster holds, in the order a
// platform is built up: what teams ask for, what that becomes, and what
// it all runs on.
export const CATEGORIES: { id: string; one: string; many: string; hint: string }[] = [
  { id: "claim", one: "claim", many: "Claims", hint: "What a team asked for, in its namespace. Each is backed by a composite resource" },
  { id: "composite", one: "composite resource", many: "Composite resources", hint: "XRs: instances of your APIs, each made of other resources" },
  { id: "managed", one: "managed resource", many: "Managed resources", hint: "MRs: one external resource each, reconciled by a provider" },
  { id: "providerconfig", one: "provider config", many: "Provider configs", hint: "How a provider reaches its external API" },
  { id: "package", one: "package", many: "Packages", hint: "Providers, functions, configurations and their revisions" },
  { id: "api", one: "API definition", many: "APIs", hint: "What your platform offers: composite resource definitions, compositions and their revisions" },
  { id: "crossplane", one: "Crossplane object", many: "Other Crossplane", hint: "Usages, environment configs, operations and the rest of Crossplane's own kinds" },
  { id: "composed", one: "Kubernetes resource", many: "Kubernetes resources", hint: "Composed by a composite, but not Crossplane's: a ConfigMap, a Deployment" },
];
export const categoryName = (id: string) => CATEGORIES.find((c) => c.id === id)?.one ?? id;

// rowGo makes a whole table row lead where its name leads. Links and
// buttons inside the row keep doing what they do, and so does selecting
// text; the name stays a real link, for the keyboard and for a new tab.
export function rowGo(to: string) {
  return {
    className: "go",
    onClick: (e: React.MouseEvent) => {
      if ((e.target as Element).closest("a, button, input") || getSelection()?.toString()) return;
      if (e.metaKey || e.ctrlKey) open(to, "_blank");
      else navigate(to);
    },
  };
}

// ObjectLink names an object and leads to its page.
export function ObjectLink({ o, kind = true }: { o: Row; kind?: boolean }) {
  const name = `${o.namespace ? `${o.namespace}/` : ""}${o.name}`;
  return (
    <Link to={`/o/${o.uid}`} className="obj" title={`${o.kind} ${name}: ${o.state}`}>
      <i className={`dot ${o.state}`} />
      {kind && <span className="dim">{o.kind} </span>}
      <span className="mono">{name}</span>
    </Link>
  );
}

// Counts shows how many there are and how many are not ready, each leading
// to the list of them. The two numbers keep their columns down a table.
export function Counts({ c, q }: { c: Count; q: string }) {
  if (c.total === 0) return <span className="none">0</span>;
  return (
    <span className="counts">
      <Link to={listPath(q)} className="tot"><Num n={c.total} /></Link>
      {c.unready > 0 ? (
        <Link to={notReady(q)} className="bad">{c.unready.toLocaleString()} not ready</Link>
      ) : (
        <span className="ok">all ready</span>
      )}
    </span>
  );
}

// Cols sets a table's column widths, in pixels.
function Cols({ w }: { w: number[] }) {
  return (
    <colgroup>
      {w.map((x, i) => (
        <col key={i} style={{ width: x }} />
      ))}
    </colgroup>
  );
}

// Table always fills the width it is given. A column is either a number,
// which is its width in pixels, or a share of what the pixel columns
// leave: "2fr" gets twice what "1fr" gets, and 0 is "1fr". A percentage is
// read as a share too. So a table never has a squeezed column beside an
// empty one, and it scrolls sideways only when the window is too narrow to
// give the shared columns flex pixels each on average.
export function Table({ cols, flex = 120, className = "", children }: { cols: (number | string)[]; flex?: number; className?: string; children: ReactNode }) {
  const wrap = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = wrap.current!;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const share = (c: number | string) => (typeof c === "number" ? (c === 0 ? 1 : 0) : parseFloat(c) || 1);
  const fixed = cols.reduce<number>((n, c) => n + (share(c) ? 0 : (c as number)), 0);
  const shares = cols.reduce<number>((n, c) => n + share(c), 0);
  const total = Math.max(width, fixed + flex * cols.filter((c) => share(c)).length);
  const px = cols.map((c) => (share(c) ? Math.floor(((total - fixed) * share(c)) / shares) : (c as number)));
  return (
    <div className="tw" ref={wrap}>
      <table className={`t ${className}`} style={{ width: total }}>
        <Cols w={px} />
        {children}
      </table>
    </div>
  );
}

export function Copy({ text, label = "Copy" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      className="small"
      onClick={() =>
        navigator.clipboard.writeText(text).then(() => {
          setDone(true);
          setTimeout(() => setDone(false), 1200);
        })
      }
    >
      {done ? "Copied" : label}
    </button>
  );
}

export type Tone = "ok" | "warn" | "bad";

// Hero opens a page with its verdict: one sentence that says how things
// stand, and under it whatever shows the whole at a glance.
export function Hero({ tone, title, sub, aside, children }: { tone: Tone; title: ReactNode; sub?: ReactNode; aside?: ReactNode; children?: ReactNode }) {
  return (
    <div className={`hero ${tone}`}>
      <div className="top">
        <span className="icon" aria-hidden="true">{tone === "ok" ? "✓" : "!"}</span>
        <div className="words">
          <h2>{title}</h2>
          {sub && <div className="sub">{sub}</div>}
        </div>
        {aside && <div className="aside">{aside}</div>}
      </div>
      {children}
    </div>
  );
}

// SplitBar is one whole split into healthy, unhealthy, not ready yet and
// switched off, each part labelled with its share and leading to the list
// of it.
export function SplitBar({ states, q = "", noun }: { states: Record<string, number>; q?: string; noun: string }) {
  const n = (k: string) => states[k] ?? 0;
  const parts = [
    { cls: "healthy", key: "k-ok", count: n("healthy"), word: "healthy", to: "state:healthy" },
    { cls: "unhealthy", key: "k-bad", count: n("unhealthy"), word: "unhealthy", to: "state:unhealthy" },
    { cls: "other", key: "k-warn", count: n("unknown"), word: "not ready yet", to: "state:unknown" },
    { cls: "idle", key: "k-idle", count: n("inactive") + n("deleting"), word: "inactive or being deleted", to: "state:inactive state:deleting" },
  ];
  const total = parts.reduce((t, p) => t + p.count, 0);
  if (total === 0) return null;
  const pct = (c: number) => `${((c / total) * 100).toFixed(c / total < 0.1 ? 1 : 0)}%`;
  return (
    <>
      <div className="split-bar" role="img" aria-label={parts.map((p) => `${p.count} ${p.word}`).join(", ")}>
        {parts.map((p, i) => p.count > 0 && (
          <Link key={p.cls} to={listPath(`${q} ${p.to}`.trim())} className={p.cls} style={{ flex: `${p.count} 0 ${i === 0 ? "0" : "auto"}` }} title={`Show the ${p.count.toLocaleString()} ${p.word}`}>
            {pct(p.count)}
          </Link>
        ))}
      </div>
      <div className="legend">
        {parts.map((p, i) => (i === 0 || p.count > 0) && (
          <Link key={p.cls} to={listPath(`${q} ${p.to}`.trim())}><i className={p.key} /><b><Num n={p.count} /></b> {p.word}</Link>
        ))}
        <span>of <b><Num n={total} /></b> {noun}</span>
      </div>
    </>
  );
}

// Tile is one headline number with how it splits into well and not.
export function Tile({ label, c, to, word = "not ready", good = "all ready" }: { label: string; c: Count; to: string; word?: string; good?: string }) {
  const share = c.total ? c.unready / c.total : 0;
  return (
    <Link to={to} className="tile">
      <span className="label">{label}</span>
      <span className="value"><Num n={c.total} /></span>
      <Bar total={c.total} bad={c.unready} />
      <span className="foot">
        {c.total === 0 ? "none" : c.unready === 0 ? good : (
          <>
            <b>{c.unready.toLocaleString()} {word}</b> · {(share * 100).toFixed(share < 0.1 ? 1 : 0)}%
          </>
        )}
      </span>
    </Link>
  );
}

// Meter is a bar with its figures, for a table cell or a list row: how
// many there are against the largest row, and how many are not ready.
export function Meter({ c, q, scale }: { c: Count; q: string; scale: number }) {
  if (c.total === 0) return <span className="none">0</span>;
  return (
    <span className="meter">
      <Bar total={c.total} bad={c.unready} scale={scale} />
      <span className="fig">
        <Link to={listPath(q)}>{c.total.toLocaleString()}</Link>
        {c.unready > 0 && (
          <>
            {" · "}
            <Link to={notReady(q)} className="bad">{c.unready.toLocaleString()} not ready</Link>
          </>
        )}
      </span>
    </span>
  );
}
