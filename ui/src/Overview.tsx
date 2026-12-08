import { getApis, getFacets, getOverview, getPackages, listPath, NOT_READY, notReady, type Count, type OverviewLine, type Row, type Unreadable } from "./api";
import { ErrorTable } from "./Errors";
import { Bar, Copy, Hero, ObjectLink, rowGo, Section, SplitBar, Table, Tile } from "./parts";
import { Link } from "./router";
import { useLive } from "./useLive";

const sum = (m?: Record<string, number>) => Object.values(m ?? {}).reduce((a, b) => a + b, 0);

// Overview answers the first question: is the control plane well, and if
// not, where. It also has to be worth opening when everything is well, so
// it shows what there is and where it lives, not only what is broken: one
// verdict, the totals, then the same resources cut by provider, by API and
// by namespace, and last what the unhealthy ones report.
export function Overview() {
  const { data, error } = useLive(getOverview);
  const pk = useLive(getPackages).data;
  const ap = useLive(getApis).data;
  const all = useLive((s) => getFacets("", s)).data;
  const unwell = useLive((s) => getFacets(NOT_READY, s)).data;
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;

  const attention: { o: Row; what: string; why: string }[] = [];
  for (const p of pk?.packages ?? []) {
    if (p.state === "unhealthy") attention.push({ o: p, what: `${p.kind} not healthy`, why: p.summary ?? "" });
  }
  for (const a of ap?.apis ?? []) {
    if (a.established !== "True") attention.push({ o: a, what: "Definition not established", why: a.summary ?? "" });
    else if (a.compositions.length === 0)
      attention.push({ o: a, what: "API without a composition", why: `No composition is for ${a.xrKind}, so its ${a.composites.total} composites have nothing to render them` });
  }
  // What resources point at that does not exist is a platform problem too:
  // one missing provider config is why a thousand resources cannot be
  // reconciled, and each of them only says so on its own page.
  const missing = data.missing ?? [];
  const problems = attention.length + missing.length;
  const line = (label: string) => data.workload.find((l) => l.label === label);
  const packages = pk?.packages ?? [];

  const states = all?.facets.state ?? {};
  const total = sum(states);
  const unhealthy = states.unhealthy ?? 0;

  const providers = packages.filter((p) => p.kind === "Provider" && p.managed.total > 0).sort((a, b) => b.managed.total - a.managed.total);
  const apis = (ap?.apis ?? []).filter((a) => a.composites.total > 0).sort((a, b) => b.composites.total - a.composites.total);
  const namespaces = Object.entries(all?.facets.namespace ?? {})
    .filter(([ns]) => ns !== "")
    .map(([ns, n]) => ({ ns, c: { total: n, unready: unwell?.facets.namespace?.[ns] ?? 0 } }))
    .sort((a, b) => b.c.total - a.c.total);

  const tone = problems > 0 ? "bad" : unhealthy > 0 ? "warn" : "ok";

  return (
    <div className="page">
      <Hero
        tone={tone}
        title={problems > 0 ? `${problems} platform ${problems === 1 ? "problem" : "problems"}` : unhealthy > 0 ? "Platform healthy, some resources are not" : "Control plane healthy"}
        sub={
          problems > 0
            ? "Start below with platform health: a broken package or definition is usually the cause of what follows."
            : unhealthy > 0
              ? `Every package and definition is working. ${unhealthy.toLocaleString()} resources report a problem of their own.`
              : `Every package and definition is working, and all ${total.toLocaleString()} resources are ready.`
        }
      >
        <SplitBar states={states} noun="resources Crossplane manages or is made of" />
      </Hero>

      <div className="tiles">
        {(["Managed resources", "Composites", "Claims"] as const).map((l) => {
          const x = line(l);
          return x ? <Tile key={l} label={l} c={x} to={x.unready ? notReady(x.query) : listPath(x.query)} /> : null;
        })}
        {packages.length > 0 && (
          <Tile label="Packages" c={{ total: packages.length, unready: packages.filter((p) => p.state === "unhealthy").length }} to="/packages" word="not healthy" good="all healthy" />
        )}
      </div>

      {problems > 0 && (
        <Section title="Platform health" hint="Packages and definitions that are not working, and what resources point at that does not exist. Select one to see more">
          <ul className="attention">
            {attention.map((a) => (
              <li key={a.o.uid} {...rowGo(`/o/${a.o.uid}`)}>
                <span className="what">{a.what}</span>
                <ObjectLink o={a.o} kind={false} />
                <span className="why">{a.why}</span>
              </li>
            ))}
            {missing.map((m) => (
              <li key={`${m.what}/${m.name}/${m.detail ?? ""}`} {...rowGo(m.query ? listPath(m.query) : `/o/${m.uid}`)}>
                <span className="what">{m.what} does not exist</span>
                <span className="mono">{m.name}</span>
                <span className="why">
                  {m.count.toLocaleString()} {m.count === 1 ? `${m.by.slice(0, -1)} points` : `${m.by} point`} at it
                  {m.unready > 0 && `, ${m.unready.toLocaleString()} of them not ready`}
                  {m.detail && `. ${m.detail[0].toUpperCase()}${m.detail.slice(1)}`}
                </span>
              </li>
            ))}
          </ul>
        </Section>
      )}

      <div className="columns">
        {providers.length > 0 && (
          <Section title="By provider" hint="Managed resources">
            <Meters rows={providers.map((p) => ({ key: p.uid, name: <ObjectLink o={p} kind={false} />, c: p.managed, q: `category:managed provider:${p.name}` }))} />
          </Section>
        )}
        {apis.length > 0 && (
          <Section title="By API" hint="Composites" aside={apis.length > 8 ? <Link to="/apis">All {apis.length}</Link> : undefined}>
            <Meters rows={apis.slice(0, 8).map((a) => ({ key: a.uid, name: <ObjectLink o={{ ...a, name: a.xrKind }} kind={false} />, c: a.composites, q: `kind:${a.xrKind} group:${a.group}` }))} />
          </Section>
        )}
        {namespaces.length > 0 && (
          <Section title="By namespace" hint="All resources" aside={namespaces.length > 8 ? <span className="dim">Largest 8 of {namespaces.length}</span> : undefined}>
            <Meters rows={namespaces.slice(0, 8).map((n) => ({ key: n.ns, name: <Link to={listPath(`ns:${n.ns}`)} className="mono">{n.ns}</Link>, c: n.c, q: `ns:${n.ns}` }))} />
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

      <NotShown kinds={data.unreadable} />
    </div>
  );
}

// Meters is a list of wholes on one scale: bar length is how many there
// are against the largest row, and the red part is how many are not ready.
function Meters({ rows }: { rows: { key: string; name: React.ReactNode; c: Count; q: string }[] }) {
  const scale = Math.max(...rows.map((r) => r.c.total));
  return (
    <div className="meters">
      {rows.map((r) => (
        <Row key={r.key} name={r.name} c={r.c} q={r.q} scale={scale} />
      ))}
    </div>
  );
}

function Row({ name, c, q, scale }: { name: React.ReactNode; c: Count; q: string; scale: number }) {
  return (
    <>
      <span className="name">{name}</span>
      <Bar total={c.total} bad={c.unready} scale={scale} />
      <span className="fig">
        <Link to={listPath(q)}>{c.total.toLocaleString()}</Link>
        {c.unready > 0 && (
          <>
            {" · "}
            <Link to={notReady(q)} className="bad">{c.unready.toLocaleString()} not ready</Link>
          </>
        )}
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
          <tr key={l.label} {...(l.total ? rowGo(listPath(l.query)) : {})}>
            <td>{l.label}</td>
            <td className="num">{l.total ? <Link to={listPath(l.query)}>{l.total.toLocaleString()}</Link> : <span className="none">0</span>}</td>
            <td className="num">
              {l.unready ? <Link to={notReady(l.query)} className="bad">{l.unready.toLocaleString()}</Link> : <span className="none">–</span>}
            </td>
          </tr>
        ))}
      </tbody>
    </Table>
  );
}

// NotShown lists the kinds Planespotter follows but may not read. That is a
// gap in what these pages show, not a fault of the platform, so it is said
// once and quietly, with what closes the gap.
function NotShown({ kinds }: { kinds: Unreadable[] }) {
  if (kinds.length === 0) return null;
  const forbidden = kinds.filter((k) => k.forbidden);
  const byGroup = new Map<string, string[]>();
  for (const k of forbidden) byGroup.set(k.group, [...(byGroup.get(k.group) ?? []), k.resource]);
  const yaml = ["rbac:", "  extraRules:", ...[...byGroup].flatMap(([g, r]) => [`    - apiGroups: ["${g}"]`, `      resources: [${r.map((x) => `"${x}"`).join(", ")}]`])].join("\n");
  return (
    <details className="notshown" id="not-shown" open={location.hash === "#not-shown" || undefined} ref={(el) => void (el && location.hash === "#not-shown" && el.scrollIntoView())}>
      <summary>
        {kinds.length} {kinds.length === 1 ? "kind is" : "kinds are"} not shown: Planespotter may not read {kinds.length === 1 ? "it" : "them"}
      </summary>
      <div className="inside">
        {forbidden.length > 0 && (
          <>
            <p>
              The API server does not let Planespotter list these kinds, so their resources are missing from every page. Crossplane grants read access
              per provider, through the <span className="mono">crossplane-view</span> role, and that role does not cover them: usually the provider
              that installed them was removed or is not healthy. If they hold resources you want to see, add this to the chart's values:
            </p>
            <div className="snippet">
              <pre>{yaml}</pre>
              <Copy text={yaml} />
            </div>
          </>
        )}
        <Table cols={["1fr", "1.2fr", 120, "2fr"]}>
          <thead>
            <tr>
              <th>Kind</th>
              <th>Group</th>
              <th>Scope</th>
              <th>Why</th>
            </tr>
          </thead>
          <tbody>
            {kinds.map((k) => (
              <tr key={`${k.group}/${k.resource}`}>
                <td>{k.kind}</td>
                <td className="mono">{k.group || "core"}</td>
                <td>{k.namespaced ? "Namespaced" : "Cluster"}</td>
                <td className="wrap dim">{k.forbidden ? `No permission to list and watch ${k.resource}` : k.error}</td>
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
    </details>
  );
}
