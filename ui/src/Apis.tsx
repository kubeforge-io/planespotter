import { getApis } from "./api";
import { Cond, Enum, Hero, Meter, ObjectLink, Table, Tile } from "./parts";
import { useLive } from "./useLive";

// Apis lists what the platform offers: each definition with the kinds it
// creates, the compositions that implement it and how many of it exist.
export function Apis() {
  const { data, error } = useLive(getApis);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  if (data.apis.length === 0) return <p className="empty">No composite resource definitions exist, or Planespotter may not read them.</p>;
  const claims = data.apis.some((a) => a.claimKind);
  const broken = data.apis.filter((a) => a.established !== "True" || a.compositions.length === 0);
  const add = (k: "composites" | "claims") => data.apis.reduce((t, a) => ({ total: t.total + a[k].total, unready: t.unready + a[k].unready }), { total: 0, unready: 0 });
  const composites = add("composites"), claimed = add("claims");
  const maxC = Math.max(1, ...data.apis.map((a) => a.composites.total)), maxK = Math.max(1, ...data.apis.map((a) => a.claims.total));
  const n = data.apis.length;
  return (
    <div className="page">
      <Hero
        tone={broken.length ? "bad" : composites.unready ? "warn" : "ok"}
        title={broken.length ? `${broken.length} of ${n} APIs cannot be served` : `All ${n} APIs are served`}
        sub={
          broken.length
            ? `${broken.map((a) => a.xrKind).join(", ")}: a definition must be established and have a composition before anything can be made from it.`
            : "Every composite resource definition is established and has a composition to render it."
        }
      />
      <div className="tiles">
        <Tile label="APIs" c={{ total: n, unready: broken.length }} to={`/resources?q=${encodeURIComponent("kind:CompositeResourceDefinition")}`} word="not served" good="all served" />
        <Tile label="Composites" c={composites} to={`/resources?q=${encodeURIComponent("role:composite" + (composites.unready ? " -state:healthy" : ""))}`} />
        {claims && <Tile label="Claims" c={claimed} to={`/resources?q=${encodeURIComponent("role:claim" + (claimed.unready ? " -state:healthy" : ""))}`} />}
      </div>
      <Table min={claims ? 1440 : 1160} cols={[160, 0, 136, 112, 224, ...(claims ? [140, 204] : []), 200, 120]}>
        <thead>
          <tr>
            <th>Kind</th>
            <th>Group</th>
            <th>Scope</th>
            <th>Established</th>
            <th>Composites</th>
            {claims && <th>Claim kind</th>}
            {claims && <th>Claims</th>}
            <th>Compositions</th>
            <th title="The configuration package that installed it">Installed by</th>
          </tr>
        </thead>
        <tbody>
          {data.apis.map((a) => (
            <tr key={a.uid}>
              <td><ObjectLink o={{ ...a, name: a.xrKind }} kind={false} /></td>
              <td title={`${a.group} ${a.versions?.join(", ") ?? ""}`}>
                <span className="mono">{a.group}</span> <span className="enum plain">{a.versions?.join(", ")}</span>
              </td>
              <td><Enum v={a.scope || "Cluster"} /></td>
              <td><Cond v={a.established} /></td>
              <td><Meter c={a.composites} q={`kind:${a.xrKind} group:${a.group}`} scale={maxC} /></td>
              {claims && <td title={a.claimKind}>{a.claimKind || <span className="none">–</span>}</td>}
              {claims && <td>{a.claimKind ? <Meter c={a.claims} q={`kind:${a.claimKind} group:${a.group}`} scale={maxK} /> : <span className="none">–</span>}</td>}
              <td className={a.compositions.length > 1 ? "wrap" : ""}>
                {a.compositions.length === 0 && <span className="bad" title="Nothing can be created from this definition until a composition exists for it">no composition</span>}
                {a.compositions.map((c) => (
                  <div key={c.uid}><ObjectLink o={c} kind={false} /></div>
                ))}
              </td>
              <td className="dim" title={a.installedBy}>{a.installedBy || <span className="none">–</span>}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
