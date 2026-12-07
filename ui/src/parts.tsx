import type { Count, Row } from "./api";
import { listPath } from "./api";
import { Link } from "./router";

// ObjectLink names an object and leads to its page.
export function ObjectLink({ o, kind = true }: { o: Row; kind?: boolean }) {
  return (
    <Link to={`/o/${o.uid}`}>
      <span className={`dot ${o.state}`} title={o.state} />
      {kind && <span className="dim">{o.kind} </span>}
      <span className="name">{o.namespace ? `${o.namespace}/` : ""}{o.name}</span>
    </Link>
  );
}

// CountLink shows how many there are and how many are not ready, and leads
// to the list of them.
export function CountLink({ c, q }: { c: Count; q: string }) {
  if (c.total === 0) return <span className="dim">0</span>;
  return (
    <>
      <Link to={listPath(q)}>{c.total.toLocaleString()}</Link>
      {c.unready > 0 && (
        <>
          {" "}
          <Link to={listPath(`${q} -state:healthy`)} className="pill">{c.unready.toLocaleString()} not ready</Link>
        </>
      )}
    </>
  );
}

export const Cond = ({ v }: { v: string }) => <span className={`cond ${v}`}>{v || "–"}</span>;
