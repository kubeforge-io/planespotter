import { getErrors, listPath, type ErrorCluster } from "./api";
import { useRowFilter, type Field } from "./Filter";
import { Hero, rowGo, Table } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

// ErrorTable is one row per distinct failure. The message gets the width;
// the count leads because it says where to start.
export function ErrorTable({ clusters }: { clusters: ErrorCluster[] }) {
  return (
    <Table cols={[150, "3fr", "1fr"]}>
      <thead>
        <tr>
          <th className="num">Resources</th>
          <th>What they report</th>
          <th>Kinds</th>
        </tr>
      </thead>
      <tbody>
        {clusters.map((c) => {
          const max = Math.max(...clusters.map((x) => x.count));
          const kinds = Object.entries(c.kinds).sort((a, b) => b[1] - a[1]);
          return (
            <tr key={c.id} {...rowGo(listPath(`error:${c.id}`))}>
              <td className="num">
                <Link to={listPath(`error:${c.id}`)} title="List these resources">{c.count.toLocaleString()}</Link>
                <span className="errbar" style={{ width: `${Math.max(4, (c.count / max) * 100)}%` }} />
              </td>
              <td className="wrap">{c.message}</td>
              <td className="wrap dim">
                {kinds.slice(0, 4).map(([k, n]) => `${k} ${n.toLocaleString()}`).join(", ")}
                {kinds.length > 4 ? ` and ${kinds.length - 4} more kinds` : ""}
              </td>
            </tr>
          );
        })}
      </tbody>
    </Table>
  );
}

// Errors groups unhealthy resources by what they report, with identifiers
// removed, so a failure shared by a thousand resources is one row.
export function Errors() {
  const { data, error } = useLive(getErrors);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  const affected = data.clusters.reduce((n, c) => n + c.count, 0);
  const top = data.clusters[0];
  const kinds = new Set(data.clusters.flatMap((c) => Object.keys(c.kinds))).size;
  return (
    <div className="page narrow">
      <Hero
        tone={data.total ? "bad" : "ok"}
        title={data.total ? `${affected.toLocaleString()} resources report ${data.total.toLocaleString()} distinct ${data.total === 1 ? "error" : "errors"}` : "No resource reports an error"}
        sub={
          data.total
            ? `Identifiers are stripped, so one cause is one row. The most common accounts for ${Math.round((top.count / affected) * 100)}% of them.` +
              (data.clusters.length < data.total ? ` The ${data.clusters.length} most common are shown.` : "")
            : "Every resource that reports conditions reports them as true."
        }
      />
      {data.total > 0 && (
        <div className="tiles">
          <Stat label="Resources affected" value={affected} />
          <Stat label="Distinct errors" value={data.total} />
          <Stat label="Kinds affected" value={kinds} />
        </div>
      )}
      {data.clusters.length > 0 && <Clusters clusters={data.clusters} />}
    </div>
  );
}

const FIELDS: Field<ErrorCluster>[] = [
  { key: "kind", doc: "A kind that reports it", get: (c) => Object.keys(c.kinds) },
  { key: "message", alias: "text", doc: "Part of what is reported", get: (c) => c.message },
];

function Clusters({ clusters }: { clusters: ErrorCluster[] }) {
  const { shown, q, box } = useRowFilter(clusters, FIELDS, "errors");
  return (
    <>
      {box}
      {shown.length > 0 ? <ErrorTable clusters={shown} /> : <p className="empty">No error matches {q}.</p>}
    </>
  );
}

function Stat({ label, value }: { label: string; value: number }) {
  return (
    <div className="tile">
      <span className="label">{label}</span>
      <span className="value">{value.toLocaleString()}</span>
    </div>
  );
}
