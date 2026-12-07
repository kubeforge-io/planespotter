import { getOverview, listPath, type OverviewLine } from "./api";
import { CountLink } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

// Overview answers the first question: is the control plane itself well,
// and if not, where. The platform half is what the platform team runs; the
// workload half is what was built with it.
export function Overview() {
  const { data, error } = useLive(getOverview);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  return (
    <div className="detail">
      <div className="columns">
        <Block title="Platform" hint="What Crossplane runs on: packages, definitions and credentials" lines={data.platform} />
        <Block title="Workload" hint="What exists because of it" lines={data.workload} />
      </div>
      <section>
        <h3>Most common errors</h3>
        {data.errors.length === 0 ? (
          <p className="dim">No resource reports an error.</p>
        ) : (
          <table className="errors">
            <tbody>
              {data.errors.map((c) => (
                <tr key={c.id}>
                  <td className="num"><Link to={listPath(`error:${c.id}`)}>{c.count.toLocaleString()}</Link></td>
                  <td className="wrap">{c.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {data.errorTotal > data.errors.length && <p><Link to="/errors">All {data.errorTotal} errors</Link></p>}
      </section>
      {data.unreadable && data.unreadable.length > 0 && (
        <section>
          <h3>Kinds Planespotter cannot read</h3>
          <p className="dim">Resources of these kinds are missing from every page. Grant get, list and watch to fix it.</p>
          <table>
            <tbody>
              {data.unreadable.map((k) => (
                <tr key={k.id}>
                  <td>{k.kind}</td>
                  <td className="dim">{k.group || "core"}</td>
                  <td className="cond False">{k.state}</td>
                  <td className="msg" title={k.error}>{k.error}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </div>
  );
}

function Block({ title, hint, lines }: { title: string; hint: string; lines: OverviewLine[] }) {
  return (
    <section>
      <h3>{title}</h3>
      <p className="dim">{hint}</p>
      <table className="auto">
        <tbody>
          {lines.map((l) => (
            <tr key={l.label}>
              <td>{l.label}</td>
              <td className="num"><CountLink c={l} q={l.query} /></td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}
