import { getPackages, type Package } from "./api";
import { notReady } from "./api";
import { useRowFilter, type Field } from "./Filter";
import { Cond, Hero, Meter, ObjectLink, rowGo, Section, Table, Tile } from "./parts";
import { useLive } from "./useLive";

const GROUPS: { kind: string; title: string; hint: string }[] = [
  { kind: "Provider", title: "Providers", hint: "Install managed resource kinds and reconcile them against an external API" },
  { kind: "Function", title: "Functions", hint: "Run as steps of composition pipelines" },
  { kind: "Configuration", title: "Configurations", hint: "Install definitions and compositions" },
];

// An image reference is a repository and a version, and they are read
// separately: the version is what changes and what gets compared.
export function splitImage(image: string): [string, string] {
  const at = image.indexOf("@");
  if (at >= 0) return [image.slice(0, at), image.slice(at + 1, at + 20) + "…"];
  const colon = image.lastIndexOf(":");
  return colon > image.lastIndexOf("/") ? [image.slice(0, colon), image.slice(colon + 1)] : [image, ""];
}

const FIELDS: Field<Package>[] = [
  { key: "name", doc: "Part of its name", get: (p) => p.name },
  { key: "type", alias: "kind", doc: "Provider, Function or Configuration", get: (p) => p.kind },
  { key: "state", doc: "How it is doing", get: (p) => p.state },
  { key: "version", doc: "The version installed", get: (p) => splitImage(p.image)[1] },
  { key: "source", alias: "image", doc: "Where the package comes from", get: (p) => splitImage(p.image)[0] },
];
const NONE: Package[] = [];

// Packages is everything installed into Crossplane, by what it does.
export function Packages() {
  const { data, error } = useLive(getPackages);
  const { shown, q, box } = useRowFilter(data?.packages ?? NONE, FIELDS, "packages");
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  const bad = data.packages.filter((p) => p.state !== "healthy");
  const n = data.packages.length;
  const maxManaged = Math.max(1, ...data.packages.map((p) => p.managed.total));
  const managed = data.packages.reduce((a, p) => ({ total: a.total + p.managed.total, unready: a.unready + p.managed.unready }), { total: 0, unready: 0 });
  return (
    <div className="page">
      {n === 0 ? (
        <p className="empty">No packages are installed, or Planespotter may not read them.</p>
      ) : (
        <>
          <Hero
            tone={bad.length ? "bad" : "ok"}
            title={bad.length ? `${bad.length} of ${n} packages not healthy` : `All ${n} packages healthy`}
            sub={
              bad.length
                ? `${bad.map((p) => p.name).join(", ")}. A provider that is not healthy stops reconciling every resource of its kinds.`
                : "Everything installed into Crossplane is installed and running."
            }
          />
          <div className="tiles">
            {GROUPS.map((g) => {
              const rows = data.packages.filter((p) => p.kind === g.kind);
              return rows.length ? (
                <Tile key={g.kind} label={g.title} c={{ total: rows.length, unready: rows.filter((p) => p.state !== "healthy").length }} to={`/resources?q=${encodeURIComponent(`kind:${g.kind}`)}`} word="not healthy" good="all healthy" />
              ) : null;
            })}
            {managed.total > 0 && <Tile label="Managed resources" c={managed} to={managed.unready ? notReady("category:managed") : "/resources?q=category:managed"} />}
          </div>
          {box}
          {shown.length === 0 && <p className="empty">No package matches {q}.</p>}
        </>
      )}
      {GROUPS.map((g) => {
        const rows = shown.filter((p) => p.kind === g.kind);
        if (rows.length === 0) return null;
        const provider = g.kind === "Provider", fn = g.kind === "Function";
        const cols = ["2fr", 120, 96, 96, ...(provider ? [76, "2fr"] : fn ? [130] : []), "3fr"];
        return (
          <Section key={g.kind} title={`${g.title} · ${rows.length}`} hint={g.hint}>
            <Table cols={cols}>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Version</th>
                  <th>Installed</th>
                  <th>Healthy</th>
                  {provider && <th className="num" title="Kinds this provider installed">Kinds</th>}
                  {provider && <th>Managed resources</th>}
                  {fn && <th className="num" title="Compositions with a pipeline step that calls it">Compositions</th>}
                  <th>Source</th>
                </tr>
              </thead>
              {rows.map((p: Package) => {
                const [repo, version] = splitImage(p.image);
                return (
                  <tbody key={p.uid}>
                    <tr {...rowGo(`/o/${p.uid}`)} className={`go ${p.summary ? "has-sub" : ""}`}>
                      <td><ObjectLink o={p} kind={false} /></td>
                      <td className="mono" title={p.revision ? `Active revision ${p.revision}` : ""}>{version || <span className="none">–</span>}</td>
                      <td><Cond v={p.installed} /></td>
                      <td><Cond v={p.healthy} /></td>
                      {provider && <td className="num">{p.kinds}</td>}
                      {provider && <td><Meter c={p.managed} q={`category:managed provider:${p.name}`} scale={maxManaged} /></td>}
                      {fn && <td className="num">{p.compositions}</td>}
                      <td className="mono dim" title={p.image}>{repo}</td>
                    </tr>
                    {p.summary && (
                      <tr className="sub bad">
                        <td colSpan={cols.length}>{p.summary}</td>
                      </tr>
                    )}
                  </tbody>
                );
              })}
            </Table>
          </Section>
        );
      })}
    </div>
  );
}
