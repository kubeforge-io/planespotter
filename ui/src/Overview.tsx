import { getApis, getOverview, getPackages, listPath, type OverviewLine, type Row } from "./api";
import { ErrorTable } from "./Errors";
import { ObjectLink, PageHead, Table } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

// Overview answers the first question: is the control plane itself well,
// and if not, where. Platform problems come first because one broken
// provider explains a thousand broken resources.
export function Overview() {
  const { data, error } = useLive(getOverview);
  const pk = useLive(getPackages).data;
  const ap = useLive(getApis).data;
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;

  const attention: { o: Row; what: string; why: string }[] = [];
  for (const p of pk?.packages ?? []) {
    if (p.state !== "healthy") attention.push({ o: p, what: `${p.kind} not healthy`, why: p.summary ?? "" });
  }
  for (const a of ap?.apis ?? []) {
    if (a.established !== "True") attention.push({ o: a, what: "Definition not established", why: a.summary ?? "" });
    else if (a.compositions.length === 0)
      attention.push({ o: a, what: "API without a composition", why: `Nothing implements ${a.xrKind}; ${a.composites.total} composites of it cannot be rendered` });
  }
  const unreadable = data.unreadable ?? [];

  return (
    <div className="page narrow">
      <PageHead title="Overview" />
      <section>
        <h3>Platform health</h3>
        {attention.length === 0 && unreadable.length === 0 ? (
          <p className="allgood">Every package is healthy, and every API is established and has a composition.</p>
        ) : (
          <ul className="attention">
            {attention.map((a) => (
              <li key={a.o.uid}>
                <span className="bad">{a.what}</span>
                <ObjectLink o={a.o} kind={false} />
                <span className="why">{a.why}</span>
              </li>
            ))}
            {unreadable.map((k) => (
              <li key={k.id}>
                <span className="warn">Kind {k.state}</span>
                <span className="mono">{k.kind}.{k.group || "core"}</span>
                <span className="why">{k.error || "Its resources are missing from every page. Grant get, list and watch to fix it."}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
      <div className="columns">
        <Block title="Platform" hint="What Crossplane runs on: packages, definitions and credentials" lines={data.platform} />
        <Block title="Workload" hint="What exists because of it" lines={data.workload} />
      </div>
      <section>
        <h3>Most common errors</h3>
        {data.errors.length === 0 ? <p className="allgood">No resource reports an error.</p> : <ErrorTable clusters={data.errors} />}
        {data.errorTotal > data.errors.length && <p className="more"><Link to="/errors">All {data.errorTotal} distinct errors</Link></p>}
      </section>
    </div>
  );
}

function Block({ title, hint, lines }: { title: string; hint: string; lines: OverviewLine[] }) {
  return (
    <section>
      <h3>{title}</h3>
      <p className="dim">{hint}</p>
      <Table cols={[0, 90, 130]}>
        <thead>
          <tr>
            <th>What</th>
            <th className="num">Total</th>
            <th className="num">Not ready</th>
          </tr>
        </thead>
        <tbody>
          {lines.map((l) => (
            <tr key={l.label}>
              <td>{l.label}</td>
              <td className="num">{l.total ? <Link to={listPath(l.query)}>{l.total.toLocaleString()}</Link> : <span className="none">0</span>}</td>
              <td className="num">
                {l.unready ? <Link to={listPath(`${l.query} -state:healthy`)} className="bad">{l.unready.toLocaleString()}</Link> : <span className="none">–</span>}
              </td>
            </tr>
          ))}
        </tbody>
      </Table>
    </section>
  );
}
