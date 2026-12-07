import { useEffect, useMemo, useState } from "react";
import { getEvents, getYAML, type KubeEvent, type RawObject } from "./api";
import { Ago, Copy, Enum, Table } from "./parts";

// Yaml shows the object as the API server holds it now. It is fetched when
// opened and again whenever the object's resourceVersion moves.
export function Yaml({ uid, resourceVersion }: { uid: string; resourceVersion: string }) {
  const [raw, setRaw] = useState<RawObject | null>(null);
  const [error, setError] = useState("");
  const [folded, setFolded] = useState<Set<string>>(new Set());
  useEffect(() => {
    const ctl = new AbortController();
    getYAML(uid, ctl.signal)
      .then((r) => {
        setRaw(r);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [uid, resourceVersion]);

  // Top-level keys are the units people jump between: spec against status.
  const blocks = useMemo(() => {
    const out: { key: string; lines: string[] }[] = [];
    for (const line of (raw?.yaml ?? "").split("\n")) {
      const top = /^([A-Za-z][\w]*):/.exec(line);
      if (top) out.push({ key: top[1], lines: [line] });
      else if (out.length && line !== "") out[out.length - 1].lines.push(line);
    }
    return out;
  }, [raw]);

  if (error) return <p className="error">{error}</p>;
  if (!raw) return <p className="empty">Fetching from the API server</p>;
  const toggle = (k: string) =>
    setFolded((f) => {
      const n = new Set(f);
      if (!n.delete(k)) n.add(k);
      return n;
    });
  return (
    <div className="yaml">
      <div className="toolbar">
        <span className="label">Show</span>
        {blocks.filter((b) => b.lines.length > 1).map((b) => (
          <button key={b.key} className={`chip ${folded.has(b.key) ? "" : "on"}`} onClick={() => toggle(b.key)} aria-pressed={!folded.has(b.key)} title="Show or hide this section">
            {folded.has(b.key) ? "" : "✓ "}{b.key}
          </button>
        ))}
        <Copy text={raw.yaml} label="Copy YAML" />
        <span className="dim push" title="Read from the API server when this tab opened, and again whenever the object changes">
          live · resourceVersion {raw.resourceVersion}
          {raw.hidden && raw.hidden.length > 0 && <> · left out: {raw.hidden.join(", ")}</>}
        </span>
      </div>
      <pre>
        {blocks.map((b) =>
          folded.has(b.key) ? (
            <div key={b.key} className="fold" onClick={() => toggle(b.key)}>{b.key}: … {b.lines.length - 1} lines hidden</div>
          ) : (
            b.lines.map((line, i) => <Line key={`${b.key}${i}`} text={line} />)
          ),
        )}
      </pre>
      <div className="toolbar" style={{ marginTop: 8 }}>
        <code title="The same object from a terminal">{raw.command}</code>
        <Copy text={raw.command} />
      </div>
    </div>
  );
}

// Line colours a key apart from its value. It is not a YAML parser, and
// does not need to be: the server wrote this YAML in one regular style.
function Line({ text }: { text: string }) {
  const m = /^(\s*(?:- )*)([^\s:#"'][^:]*):(\s.*|)$/.exec(text);
  if (!m) return <div>{text || " "}</div>;
  return (
    <div>
      {m[1]}
      <span className="k">{m[2]}</span>:{m[3]}
    </div>
  );
}

export function Events({ uid, resourceVersion }: { uid: string; resourceVersion: string }) {
  const [data, setData] = useState<{ events: KubeEvent[]; unavailable?: string } | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const ctl = new AbortController();
    getEvents(uid, ctl.signal)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [uid, resourceVersion]);
  if (error) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Fetching from the API server</p>;
  if (data.unavailable) return <p className="warn">{data.unavailable}</p>;
  if (data.events.length === 0)
    return <p className="empty">No events. Kubernetes keeps them for about an hour, so a resource that has been quiet has none.</p>;
  return (
    <Table min={900} cols={[92, 96, "18%", 0, 72, "20%"]}>
      <thead>
        <tr>
          <th>Last seen</th>
          <th>Type</th>
          <th>Reason</th>
          <th>Message</th>
          <th className="num">Count</th>
          <th>From</th>
        </tr>
      </thead>
      <tbody>
        {data.events.map((e, i) => (
          <tr key={i}>
            <td><Ago t={e.last} suffix=" ago" /></td>
            <td><Enum v={e.type} tone={e.type === "Warning" ? "warn" : "neutral"} /></td>
            <td className="reason" title={e.reason}>{e.reason}</td>
            <td className="wrap">{e.message}</td>
            <td className="num">{e.count}</td>
            <td className="dim" title={e.source}>{e.source}</td>
          </tr>
        ))}
      </tbody>
    </Table>
  );
}
