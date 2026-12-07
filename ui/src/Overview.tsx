import { getApis, getOverview, getPackages, listPath, type Count, type OverviewLine, type Row } from "./api";
import { ErrorTable } from "./Errors";
import { Bar, ObjectLink, PageHead, Section, Table } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

// Overview answers the first question: is the control plane itself well,
// and if not, where. It reads top to bottom from the widest question to the
// narrowest: how much is broken, is the platform to blame, which provider
// or API holds the damage, and what the resources themselves say.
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
      attention.push({ o: a, what: "API without a composition", why: `No composition is for ${a.xrKind}, so its ${a.composites.total} composites have nothing to render them` });
  }
  const unreadable = data.unreadable ?? [];
  const line = (label: string) => data.workload.find((l) => l.label === label);
  const providers = (pk?.packages ?? []).filter((p) => p.kind === "Provider" && p.managed.total > 0).sort((a, b) => b.managed.unready - a.managed.unready);
  const apis = (ap?.apis ?? []).filter((a) => a.composites.total > 0).sort((a, b) => b.composites.unready - a.composites.unready);
  const packages = pk?.packages ?? [];

  return (
    <div className="page narrow">
      <PageHead title="Overview" />
      <div className="tiles">
        <Tile label="Managed resources" line={line("Managed resources")} />
        <Tile label="Composites" line={line("Composites")} />
        <Tile label="Claims" line={line("Claims")} />
        {packages.length > 0 && (
          <Link to="/packages" className="tile">
            <span className="label">Packages</span>
            <span className="value">{packages.length}</span>
            <Bar total={packages.length} bad={packages.filter((p) => p.state !== "healthy").length} />
            <Foot c={{ total: packages.length, unready: packages.filter((p) => p.state !== "healthy").length }} word="not healthy" good="all healthy" />
          </Link>
        )}
      </div>

      <Section title="Platform health" hint="Packages, definitions and what Planespotter may read">
        {attention.length === 0 && unreadable.length === 0 ? (
          <p className="allgood">Every package is healthy, and every API is established and has a composition.</p>
        ) : (
          <ul className="attention">
            {attention.map((a) => (
              <li key={a.o.uid}>
                <span className="what">{a.what}</span>
                <ObjectLink o={a.o} kind={false} />
                <span className="why">{a.why}</span>
              </li>
            ))}
            {unreadable.map((k) => (
              <li key={k.id}>
                <span className="what">Kind {k.state}</span>
                <span className="mono">{k.kind}.{k.group || "core"}</span>
                <span className="why">{k.error || "Its resources are missing from every page. Grant get, list and watch to fix it."}</span>
              </li>
            ))}
          </ul>
        )}
      </Section>

      <div className="columns">
        {providers.length > 0 && (
          <Section title="Managed resources by provider" hint="Share not ready">
            <div className="meters">
              {providers.map((p) => (
                <Meter key={p.uid} name={<ObjectLink o={p} kind={false} />} c={p.managed} q={`role:managed provider:${p.name}`} />
              ))}
            </div>
          </Section>
        )}
        {apis.length > 0 && (
          <Section title="Composites by API" hint="Share not ready" aside={apis.length > 8 ? <Link to="/apis">All {apis.length} APIs</Link> : undefined}>
            <div className="meters">
              {apis.slice(0, 8).map((a) => (
                <Meter key={a.uid} name={<ObjectLink o={{ ...a, name: a.xrKind }} kind={false} />} c={a.composites} q={`kind:${a.xrKind} group:${a.group}`} />
              ))}
            </div>
          </Section>
        )}
      </div>

      <Section
        title="Most common errors"
        hint="What unhealthy resources report, identifiers stripped"
        aside={data.errorTotal > data.errors.length ? <Link to="/errors">All {data.errorTotal} distinct errors</Link> : undefined}
      >
        {data.errors.length === 0 ? <p className="allgood">No resource reports an error.</p> : <ErrorTable clusters={data.errors} />}
      </Section>

      <Section title="Platform inventory" hint="What Crossplane runs on">
        <Inventory lines={data.platform} />
      </Section>
    </div>
  );
}

function Foot({ c, word = "not ready", good = "all ready" }: { c: Count; word?: string; good?: string }) {
  if (c.total === 0) return <span className="foot">none</span>;
  if (c.unready === 0) return <span className="foot">{good}</span>;
  return (
    <span className="foot">
      <b>{c.unready.toLocaleString()} {word}</b> · {((c.unready / c.total) * 100).toFixed(c.unready / c.total < 0.1 ? 1 : 0)}%
    </span>
  );
}

// Tile is one headline number with the share of it that is not ready.
function Tile({ label, line }: { label: string; line?: OverviewLine }) {
  if (!line) return null;
  return (
    <Link to={listPath(line.unready ? `${line.query} -state:healthy` : line.query)} className="tile" title={line.unready ? "List those not ready" : "List them"}>
      <span className="label">{label}</span>
      <span className="value">{line.total.toLocaleString()}</span>
      <Bar total={line.total} bad={line.unready} />
      <Foot c={line} />
    </Link>
  );
}

// Meter is one row of a list of shares: a name, a bar and the figures.
function Meter({ name, c, q }: { name: React.ReactNode; c: Count; q: string }) {
  return (
    <>
      <span>{name}</span>
      <Bar total={c.total} bad={c.unready} />
      <span className="fig">
        {c.unready > 0 ? <Link to={listPath(`${q} -state:healthy`)}><b>{c.unready.toLocaleString()}</b></Link> : "0"} of{" "}
        <Link to={listPath(q)}>{c.total.toLocaleString()}</Link>
      </span>
    </>
  );
}

function Inventory({ lines }: { lines: OverviewLine[] }) {
  return (
    <Table cols={[0, 110, 130]}>
      <thead>
        <tr>
          <th>Kind of object</th>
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
  );
}
