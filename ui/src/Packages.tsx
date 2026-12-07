import { getPackages, type Package } from "./api";
import { Cond, Counts, ObjectLink, PageHead, Table } from "./parts";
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

// Packages is everything installed into Crossplane, by what it does.
export function Packages() {
  const { data, error } = useLive(getPackages);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  return (
    <div className="page narrow">
      <PageHead title="Packages" hint="What is installed into Crossplane, and whether each is working" />
      {data.packages.length === 0 && <p className="empty">No packages are installed, or Planespotter may not read them.</p>}
      {GROUPS.map((g) => {
        const rows = data.packages.filter((p) => p.kind === g.kind);
        if (rows.length === 0) return null;
        const provider = g.kind === "Provider", fn = g.kind === "Function";
        const cols = ["24%", 110, 86, 86, ...(provider ? [64, 210] : fn ? [120] : []), 0];
        return (
          <section key={g.kind}>
            <h3>{g.title} <span className="dim">{rows.length}</span></h3>
            <p className="dim">{g.hint}</p>
            <Table min={900} cols={cols}>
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
                    <tr className={p.summary ? "has-sub" : ""}>
                      <td><ObjectLink o={p} kind={false} /></td>
                      <td className="mono" title={p.revision ? `Active revision ${p.revision}` : ""}>{version || <span className="none">–</span>}</td>
                      <td><Cond v={p.installed} /></td>
                      <td><Cond v={p.healthy} /></td>
                      {provider && <td className="num">{p.kinds}</td>}
                      {provider && <td><Counts c={p.managed} q={`role:managed provider:${p.name}`} /></td>}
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
          </section>
        );
      })}
    </div>
  );
}
