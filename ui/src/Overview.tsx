import { useState } from "react";
import { getApis, getFacets, getOverview, getPackages, getVersions, listPath, notReady, WORKLOAD, type ApiDef, type Missing, type Overview as OverviewData, type OverviewLine, type Package, type Unreadable, type Version } from "./api";
import { Copy, Hero, rowGo, Section, SplitBar, Table } from "./parts";
import { Link } from "./router";
import { GROUPS, TileMap, useWidth, type Group } from "./TileMap";
import { useLive } from "./useLive";

const sum = (m?: Record<string, number>) => Object.values(m ?? {}).reduce((a, b) => a + b, 0);

// Overview answers the first question: is the control plane well, and if
// not, where. It is laid out the same either way, so nothing moves when
// something breaks: a verdict with the totals, a map of what runs, the six
// things everything else is built on, a day of changes and what the
// resources that are not ready report. Each part is worth reading when all
// is well, and each leads to the list behind it.
export function Overview() {
  const { data, error } = useLive(getOverview);
  const pk = useLive(getPackages).data;
  const ap = useLive(getApis).data;
  const vs = useLive(getVersions).data;
  // The verdict and the map count the workload only. The platform has its
  // checks and its inventory, and counting its objects here too would make a
  // total no figure beside it adds up to.
  const all = useLive((s) => getFacets(WORKLOAD, s)).data;
  const [by, setBy] = useState<Group>(() => {
    const g = new URLSearchParams(location.search).get("by") as Group;
    return GROUPS.includes(g) ? g : "provider";
  });
  if (error && !data) return <p className="error">{error}</p>;
  if (!data || !all) return <p className="empty">Loading</p>;

  const checks = platformChecks(data, pk?.packages ?? [], ap?.apis ?? []);
  const failing = checks.filter((c) => c.bad.length > 0).length;
  const line = (label: string) => data.workload.find((l) => l.label === label);
  const packages = pk?.packages ?? [];
  const unwell = packages.filter((p) => p.state === "unhealthy").length;

  const states = all.facets.state ?? {};
  const whole = sum(states);
  const unready = (states.unhealthy ?? 0) + (states.unknown ?? 0);
  const active = whole - (states.inactive ?? 0) - (states.deleting ?? 0);
  const tone = failing > 0 ? "bad" : unready > 0 ? "warn" : "ok";

  return (
    <div className="page overview">
      <Hero
        tone={tone}
        title={failing > 0 ? `${failing} platform ${failing === 1 ? "check fails" : "checks fail"}` : unready > 0 ? "Platform healthy, some resources are not" : "Control plane healthy"}
        sub={unready > 0 ? `${unready.toLocaleString()} of ${whole.toLocaleString()} resources are not ready` : `All ${active.toLocaleString()} active resources are ready`}
        aside={
          <>
            {(["Composites", "Managed resources", "Claims", "Other composed resources"] as const).map((l) => {
              const x = line(l);
              return x && x.total > 0 ? <Figure key={l} label={l === "Other composed resources" ? "Other composed" : l} value={x.total} to={x.unready ? notReady(x.query) : listPath(x.query)} bad={x.unready ? `${x.unready.toLocaleString()} not ready` : ""} good="all ready" /> : null;
            })}
            {packages.length > 0 && <Figure label="Packages" value={packages.length} to="/packages" bad={unwell ? `${unwell} not healthy` : ""} good="all healthy" />}
            {ap && ap.apis.length > 0 && <Figure label="APIs" value={ap.apis.length} to="/apis" bad="" good={`${ap.apis.reduce((n, a) => n + a.compositions.length, 0)} compositions`} />}
          </>
        }
      >
        <SplitBar states={states} noun="resources" />
      </Hero>

      <div className="board">
        <TileMap
          page={all}
          by={by}
          onBy={(g) => {
            setBy(g);
            // Kept in the address, so a link to the overview opens the same map.
            history.replaceState(null, "", g === "provider" ? location.pathname : `?by=${g}`);
          }}
        />
        <section className="panel platform">
          <header className="sechead">
            <h3>Platform</h3>
            {vs ? (
              <span className="hint runs">
                <Runs what="Crossplane" v={vs.crossplane} /> on <Runs what="Kubernetes" v={vs.kubernetes} />
              </span>
            ) : (
              <span className="hint">What everything else is built on</span>
            )}
          </header>
          <ul className="checks">
            {checks.map((c) => <CheckRow key={c.label} c={c} />)}
          </ul>
        </section>
        <Day changes={data.changes} />
        <section className="panel errs">
          <header className="sechead">
            <h3>Most common errors</h3>
            {data.errorTotal > 0 && <span className="aside"><Link to="/errors">All {data.errorTotal.toLocaleString()}</Link></span>}
          </header>
          {data.errors.length === 0 ? (
            <p className="nothing"><i className="dot healthy" />No resource reports an error</p>
          ) : (
            <ul>
              {data.errors.slice(0, 4).map((e) => (
                <li key={e.id} {...rowGo(listPath(`error:${e.id}`))}>
                  <Link to={listPath(`error:${e.id}`)} className="n" title="List these resources">{e.count.toLocaleString()}</Link>
                  <span className="m" title={e.message}>{e.message}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>

      <Section title="Platform inventory" hint="What Crossplane runs on">
        <Inventory lines={data.platform} />
      </Section>

      <NotShown kinds={data.unreadable} />
    </div>
  );
}

// Figure is one total in the verdict, with what is wrong with it if anything.
function Figure({ label, value, to, bad, good }: { label: string; value: number; to: string; bad: string; good: string }) {
  return (
    <Link to={to} className="figure">
      <span className="label">{label}</span>
      <span className="value">{value.toLocaleString()}</span>
      <span className="foot">{bad ? <b>{bad}</b> : good}</span>
    </Link>
  );
}

// Runs is the version of one part of the control plane: what everything
// else is built on, by name. Not known, it is a dash that says why when
// pointed at: a gap in what may be read, not a fault of the platform.
function Runs({ what, v }: { what: string; v: Version }) {
  return (
    <span className="run" title={v.version ? undefined : v.why}>
      {what} {v.version ? <span className="mono">{v.version}</span> : <span className="none">–</span>}
    </span>
  );
}

// Check is one of the things the platform is built on. bad lists what is
// wrong with it, the one that stops the most resources first.
interface Check {
  label: string;
  // good is what the line says when nothing is wrong.
  good: string;
  // Each reads "lead name why", the name leading to it.
  bad: { lead?: string; name: string; why: string; to: string; hit: number }[];
  // more is where all of them are listed, when there is such a page.
  more?: string;
}

// platformChecks is always the same six lines, in the order one breaks the
// next: packages, then the APIs and compositions built from them, then what
// resources point at.
function platformChecks(data: OverviewData, packages: Package[], apis: ApiDef[]): Check[] {
  const of = (kind: string, label: string): Check => {
    const mine = packages.filter((p) => p.kind === kind);
    return {
      label,
      good: mine.length ? `${mine.length} healthy` : "none installed",
      bad: mine.filter((p) => p.state === "unhealthy").map((p) => ({ name: p.name, why: "is not healthy", to: `/o/${p.uid}`, hit: p.managed?.unready ?? 0 })),
      more: "/packages",
    };
  };
  const compositions = data.platform.find((l) => l.label === "Compositions");
  const missing = data.missing ?? [];
  const target = (m: Missing) => (m.query ? listPath(m.query) : `/o/${m.uid}`);
  const checks: Check[] = [
    of("Provider", "Providers"),
    of("Function", "Functions"),
    of("Configuration", "Configurations"),
    {
      label: "APIs",
      good: apis.length ? `${apis.length} established, each with a composition` : "none defined",
      bad: apis
        .filter((a) => a.established !== "True" || a.compositions.length === 0)
        .map((a) => ({ name: a.xrKind, why: a.established !== "True" ? "is not established" : "has no composition", to: `/o/${a.uid}`, hit: a.composites.unready })),
      more: "/apis",
    },
    {
      label: "Compositions",
      good: compositions?.total ? `${compositions.total} valid` : "none defined",
      bad: [
        ...(compositions?.unready ? [{ name: `${compositions.unready} of ${compositions.total}`, why: compositions.unready === 1 ? "is not valid" : "are not valid", to: notReady(compositions.query), hit: 0 }] : []),
        ...missing.filter((m) => m.what === "Function").map((m) => ({ name: m.name, why: "is not installed", to: target(m), hit: m.unready })),
      ],
    },
    {
      label: "References",
      good: "Everything resources point at exists",
      bad: missing.filter((m) => m.what !== "Function").map((m) => ({ lead: m.what, name: m.name, why: "does not exist", to: target(m), hit: m.unready })),
    },
  ];
  for (const c of checks) c.bad.sort((a, b) => b.hit - a.hit);
  return checks;
}

// CheckRow is one line, well or not. Wrong, it names the worst and leads to
// it; the rest open under it, so the panel is six lines until asked.
function CheckRow({ c }: { c: Check }) {
  const [open, setOpen] = useState(false);
  const first = c.bad[0];
  const hit = c.bad.reduce((n, b) => n + b.hit, 0);
  return (
    <li className={first ? "bad" : ""}>
      <i className={`dot ${first ? "unhealthy" : "healthy"}`} />
      <span className="what">{c.label}</span>
      {first ? (
        <span className="say">
          {first.lead} <Link to={first.to} className="mono">{first.name}</Link> {first.why}
        </span>
      ) : (
        <span className="say dim">{c.good}</span>
      )}
      {hit > 0 && <span className="hit" title={`${hit.toLocaleString()} resources behind this are not ready`}>{hit.toLocaleString()}</span>}
      {c.bad.length > 1 && (
        <button type="button" className="quiet others" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? "Hide" : `and ${c.bad.length - 1} more`}
        </button>
      )}
      {open && (
        <ul className="rest">
          {c.bad.slice(1, 9).map((b) => (
            <li key={b.to + b.name}>
              <span>{b.lead} <Link to={b.to} className="mono">{b.name}</Link> {b.why}</span>
              {b.hit > 0 && <span className="hit">{b.hit.toLocaleString()}</span>}
            </li>
          ))}
          {c.bad.length > 9 && <li className="dim">{c.more ? <Link to={c.more}>All {c.bad.length}</Link> : `and ${c.bad.length - 9} more`}</li>}
        </ul>
      )}
    </li>
  );
}

// Day is the last 24 hours by the hour: how many resources became healthy,
// drawn up, and how many became unhealthy, drawn down, on one scale. It
// says whether a problem is fresh or old, and on a quiet day how much the
// cluster changes. It is read from when each resource got into the state it
// is in now, so one that changed twice is counted once.
function Day({ changes }: { changes: OverviewData["changes"] }) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const up = changes?.healthy ?? [], down = changes?.unhealthy ?? [];
  const hours = up.length;
  const H = 132, foot = 18, top = 12;
  const maxUp = Math.max(0, ...up), maxDown = Math.max(0, ...down);
  // Room under the line for the figure of a bar drawn down.
  const room = H - foot - top - (maxDown ? 16 : 0);
  const unit = maxUp + maxDown ? room / (maxUp + maxDown) : 0;
  const mid = top + maxUp * unit;
  const bw = hours ? width / hours : 0;
  const last = down[hours - 1] ?? 0;
  const worst = down.indexOf(maxDown);
  const said = (n: number) => (n === hours - 1 ? "The last hour" : `${hours - 1 - n} to ${hours - n} hours ago`);
  return (
    <section className="panel day">
      <header className="sechead">
        <h3>Last 24 hours</h3>
        <span className="hint">
          Resources that became <i className="sq k-ok" />healthy{maxDown > 0 && <> and <i className="sq k-bad" />unhealthy</>}, by the hour
        </span>
        <span className="aside">
          {last > 0 ? (
            <Link to={listPath("state:unhealthy since:<1h")} className="bad">{last.toLocaleString()} became unhealthy in the last hour</Link>
          ) : (
            <span className="dim">Nothing became unhealthy in the last hour</span>
          )}
        </span>
      </header>
      <div ref={ref}>
        {width > 0 && hours > 0 && (
          <svg width={width} height={H} role="img" aria-label={`${total(up).toLocaleString()} resources became healthy and ${total(down).toLocaleString()} became unhealthy in the last ${hours} hours`}>
            {up.map((u, n) => {
              const d = down[n] ?? 0;
              return (
                <g key={n}>
                  <title>{`${said(n)}: ${u.toLocaleString()} became healthy, ${d.toLocaleString()} became unhealthy`}</title>
                  <rect className="slot" x={n * bw} y={0} width={bw} height={H - foot} />
                  {u > 0 && <rect className="up" x={n * bw + 3} y={mid - Math.max(2, u * unit) - 1} width={Math.max(1, bw - 6)} height={Math.max(2, u * unit)} rx={2} />}
                  {d > 0 && <rect className="down" x={n * bw + 3} y={mid + 1} width={Math.max(1, bw - 6)} height={Math.max(2, d * unit)} rx={2} />}
                  {d > 0 && n === worst && <text className="fig" x={n * bw + bw / 2} y={mid + Math.max(2, d * unit) + 13} textAnchor="middle">{d.toLocaleString()}</text>}
                </g>
              );
            })}
            <line className="axis" x1={0} x2={width} y1={mid} y2={mid} />
            {[0, 6, 12, 18].filter((n) => n < hours).map((n) => (
              <text key={n} className="tick" x={n * bw + 3} y={H - 3}>{n === 0 ? `${hours}h ago` : `${hours - n}h`}</text>
            ))}
            <text className="tick" x={width - 3} y={H - 3} textAnchor="end">now</text>
          </svg>
        )}
      </div>
    </section>
  );
}
const total = (a: number[]) => a.reduce((x, y) => x + y, 0);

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
