import { getErrors, listPath, type ErrorCluster } from "./api";
import { PageHead, Table } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

// ErrorTable is one row per distinct failure. The message gets the width;
// the count leads because it says where to start.
export function ErrorTable({ clusters }: { clusters: ErrorCluster[] }) {
  return (
    <Table min={720} cols={[120, 0, "24%"]}>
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
            <tr key={c.id}>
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
  return (
    <div className="page narrow">
      <PageHead
        title="Errors"
        hint={
          data.total === 0
            ? "No resource reports an error."
            : `${data.total.toLocaleString()} distinct errors on ${affected.toLocaleString()} resources` +
              (data.clusters.length < data.total ? `; the ${data.clusters.length} most common shown` : "") +
              ". Identifiers are stripped, so one cause is one row."
        }
      />
      {data.clusters.length > 0 && <ErrorTable clusters={data.clusters} />}
    </div>
  );
}
