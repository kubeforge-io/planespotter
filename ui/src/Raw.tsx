import { useEffect, useMemo, useState } from "react";
import { getEvents, getPipeline, getYAML, type KubeEvent, type PipelineStep, type RawObject } from "./api";
import { Ago, Copy, Enum, ObjectLink, Table } from "./parts";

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
    <Table cols={[92, 96, "1.2fr", "3fr", 72, "1.2fr"]}>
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

// Pipeline shows the steps a composition or an operation runs, in the order
// they run: which function each calls, whether that function is there and
// well, and what the step hands it. A pipeline is only as healthy as its
// functions, and the YAML does not say which of them is broken.
export function Pipeline({ uid, resourceVersion }: { uid: string; resourceVersion: string }) {
  const [data, setData] = useState<{ mode: string; steps: PipelineStep[] } | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const ctl = new AbortController();
    getPipeline(uid, ctl.signal)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [uid, resourceVersion]);
  if (error) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Fetching from the API server</p>;
  if (data.steps.length === 0)
    return <p className="empty">{data.mode && data.mode !== "Pipeline" ? `This composition uses mode ${data.mode}, not a function pipeline.` : "This object defines no pipeline steps."}</p>;
  const broken = data.steps.filter((s) => !s.object || s.object.state === "unhealthy");
  return (
    <div className="pipeline">
      <p className={broken.length ? "bad" : "dim"}>
        {data.steps.length} {data.steps.length === 1 ? "step" : "steps"}, run in this order.{" "}
        {broken.length > 0
          ? `${broken.length === 1 ? "One calls a function that is" : `${broken.length} call functions that are`} missing or not healthy, so nothing this pipeline renders can become ready.`
          : "Every function they call is installed and healthy."}
      </p>
      <ol>
        {data.steps.map((s, i) => (
          <li key={i} className={!s.object || s.object.state === "unhealthy" ? "broken" : ""}>
            <span className="no">{i + 1}</span>
            <div className="card">
              <div className="head">
                <span className="mono step">{s.name}</span>
                <span className="dim">calls</span>
                {s.object ? <ObjectLink o={s.object} kind={false} /> : <span className="bad"><span className="mono">{s.function || "no function"}</span>, which is not installed</span>}
                {s.object?.state === "unhealthy" && <span className="bad">not healthy</span>}
                {s.credentials?.map((c) => <Enum key={c} v={`credentials: ${c}`} title="A credential this step passes to its function. Planespotter reads its name, never the Secret" />)}
              </div>
              {s.object?.summary && <p className="bad">{s.object.summary}</p>}
              {s.input ? (
                <details>
                  <summary>Input <span className="dim">{s.input.split("\n").length - 1} lines</span></summary>
                  <div className="snippet">
                    <pre>{s.input}</pre>
                    <Copy text={s.input} />
                  </div>
                </details>
              ) : (
                <p className="dim">No input.</p>
              )}
            </div>
          </li>
        ))}
      </ol>
    </div>
  );
}
