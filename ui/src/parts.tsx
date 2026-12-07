import { useState, type ReactNode } from "react";
import type { Count, Row } from "./api";
import { listPath } from "./api";
import { Link } from "./router";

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

const ROLES: Record<string, string> = {
  managed: "managed resource",
  composite: "composite resource",
  claim: "claim",
  composed: "composed resource",
  providerconfig: "provider config",
  crossplane: "Crossplane",
};
export const roleName = (r: string) => ROLES[r] ?? r;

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
      <Link to={listPath(q)} className="tot">{c.total.toLocaleString()}</Link>
      {c.unready > 0 ? (
        <Link to={listPath(`${q} -state:healthy`)} className="bad">{c.unready.toLocaleString()} not ready</Link>
      ) : (
        <span className="ok">all ready</span>
      )}
    </span>
  );
}

// Cols sets a table's column widths. A number is pixels, a string is any
// CSS width, and 0 leaves the column whatever space remains.
export function Cols({ w }: { w: (number | string)[] }) {
  return (
    <colgroup>
      {w.map((x, i) => (
        <col key={i} style={x === 0 ? undefined : { width: x }} />
      ))}
    </colgroup>
  );
}

// Table is a table that scrolls sideways on its own when the window is too
// narrow for its columns, instead of squeezing them unreadable.
export function Table({ cols, min, className = "", children }: { cols: (number | string)[]; min?: number; className?: string; children: ReactNode }) {
  return (
    <div className="tw">
      <table className={`t ${className}`} style={min ? { minWidth: min } : undefined}>
        <Cols w={cols} />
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

export function PageHead({ title, hint, children }: { title: string; hint?: ReactNode; children?: ReactNode }) {
  return (
    <div className="pagehead">
      <h2>{title}</h2>
      {hint && <span className="dim">{hint}</span>}
      {children}
    </div>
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

// SplitBar is one whole split into healthy, unhealthy and the rest, each
// part labelled with its share and leading to the list of it.
export function SplitBar({ healthy, unhealthy, other = 0, q = "", noun }: { healthy: number; unhealthy: number; other?: number; q?: string; noun: string }) {
  const total = healthy + unhealthy + other;
  if (total === 0) return null;
  const pct = (n: number) => `${((n / total) * 100).toFixed(n / total < 0.1 && n > 0 ? 1 : 0)}%`;
  const to = (t: string) => listPath(`${q} ${t}`.trim());
  return (
    <>
      <div className="split-bar" role="img" aria-label={`${healthy} healthy, ${unhealthy} unhealthy, ${other} other, of ${total}`}>
        {healthy > 0 && <Link to={to("state:healthy")} className="healthy" style={{ flex: `${healthy} 0 0` }} title={`${healthy.toLocaleString()} healthy`}>{pct(healthy)}</Link>}
        {unhealthy > 0 && <Link to={to("state:unhealthy")} className="unhealthy" style={{ flex: `${unhealthy} 0 auto` }} title={`${unhealthy.toLocaleString()} unhealthy`}>{pct(unhealthy)}</Link>}
        {other > 0 && <Link to={to("-state:healthy -state:unhealthy")} className="other" style={{ flex: `${other} 0 auto` }} title={`${other.toLocaleString()} deleting or of unknown state`}>{pct(other)}</Link>}
      </div>
      <div className="legend">
        <span><i className="k-ok" /><b>{healthy.toLocaleString()}</b> healthy</span>
        {unhealthy > 0 && <span><i className="k-bad" /><b>{unhealthy.toLocaleString()}</b> unhealthy</span>}
        {other > 0 && <span><i className="k-warn" /><b>{other.toLocaleString()}</b> deleting or unknown</span>}
        <span>of <b>{total.toLocaleString()}</b> {noun}</span>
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
      <span className="value">{c.total.toLocaleString()}</span>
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
            <Link to={listPath(`${q} -state:healthy`)} className="bad">{c.unready.toLocaleString()} not ready</Link>
          </>
        )}
      </span>
    </span>
  );
}
