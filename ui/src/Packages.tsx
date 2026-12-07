import { getPackages, type Package } from "./api";
import { Cond, CountLink, ObjectLink } from "./parts";
import { useLive } from "./useLive";

const GROUPS: { kind: string; title: string; hint: string }[] = [
  { kind: "Provider", title: "Providers", hint: "Install managed resource kinds and reconcile them against an external API" },
  { kind: "Function", title: "Functions", hint: "Run as steps of composition pipelines" },
  { kind: "Configuration", title: "Configurations", hint: "Install definitions and compositions" },
];

// Packages is everything installed into Crossplane, by what it does.
export function Packages() {
  const { data, error } = useLive(getPackages);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  return (
    <div className="detail">
      {data.packages.length === 0 && <p className="empty">No packages are installed, or Planespotter may not read them.</p>}
      {GROUPS.map((g) => {
        const rows = data.packages.filter((p) => p.kind === g.kind);
        if (rows.length === 0) return null;
        return (
          <section key={g.kind}>
            <h3>{g.title} <span className="dim">{rows.length}</span></h3>
            <p className="dim">{g.hint}</p>
            <table className="auto">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Installed</th>
                  <th>Healthy</th>
                  <th>Package</th>
                  {g.kind === "Provider" && <th>Kinds</th>}
                  {g.kind === "Provider" && <th>Managed resources</th>}
                  {g.kind === "Function" && <th>Compositions using it</th>}
                  <th>Problem</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((p: Package) => (
                  <tr key={p.uid}>
                    <td><ObjectLink o={p} kind={false} /></td>
                    <td><Cond v={p.installed} /></td>
                    <td><Cond v={p.healthy} /></td>
                    <td className="name">{p.image}</td>
                    {g.kind === "Provider" && <td className="num">{p.kinds}</td>}
                    {g.kind === "Provider" && <td><CountLink c={p.managed} q={`role:managed provider:${p.name}`} /></td>}
                    {g.kind === "Function" && <td className="num">{p.compositions}</td>}
                    <td className="msg" title={p.summary}>{p.summary}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
        );
      })}
    </div>
  );
}
