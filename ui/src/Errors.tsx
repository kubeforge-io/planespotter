import { useEffect, useState } from "react";
import { getErrors, listPath, type ErrorCluster } from "./api";
import { useRevision } from "./live";
import { Link } from "./router";

// Errors groups unhealthy resources by what they report, with identifiers
// removed, so a failure shared by a thousand resources is one row.
export function Errors() {
  const [data, setData] = useState<{ clusters: ErrorCluster[]; total: number } | null>(null);
  const [error, setError] = useState("");
  const rev = useRevision();
  useEffect(() => {
    const ctl = new AbortController();
    getErrors(ctl.signal)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [rev]);

  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  const affected = data.clusters.reduce((n, c) => n + c.count, 0);
  return (
    <div className="detail">
      <p className="count">
        {data.total === 0
          ? "No resource reports an error."
          : `${data.total.toLocaleString()} distinct errors` +
            (data.clusters.length < data.total ? `, the ${data.clusters.length} most common shown` : "") +
            `, on ${affected.toLocaleString()} resources`}
      </p>
      {data.clusters.length > 0 && (
        <table className="errors">
          <thead>
            <tr>
              <th>Resources</th>
              <th>Error</th>
              <th>Kinds</th>
            </tr>
          </thead>
          <tbody>
            {data.clusters.map((c) => (
              <tr key={c.id}>
                <td className="num">
                  <Link to={listPath(`error:${c.id}`)}>{c.count.toLocaleString()}</Link>
                </td>
                <td className="wrap">{c.message}</td>
                <td className="wrap dim">
                  {Object.entries(c.kinds)
                    .sort((a, b) => b[1] - a[1])
                    .slice(0, 6)
                    .map(([k, n]) => `${k} ${n.toLocaleString()}`)
                    .join(", ")}
                  {Object.keys(c.kinds).length > 6 ? ` and ${Object.keys(c.kinds).length - 6} more` : ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
