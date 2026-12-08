import { getApis, notReady, type ApiDef } from "./api";
import { useRowFilter, type Field } from "./Filter";
import { Cond, Enum, Hero, Meter, ObjectLink, rowGo, Table, Tile } from "./parts";
import { useLive } from "./useLive";

// Apis lists what the platform offers: each definition with the kinds it
// creates, the compositions that implement it and how many of it exist.
const FIELDS: Field<ApiDef>[] = [
  { key: "kind", doc: "The composite's kind", get: (a) => a.xrKind },
  { key: "group", doc: "Its API group", get: (a) => a.group },
  { key: "scope", doc: "Namespaced, Cluster or LegacyCluster", get: (a) => a.scope || "Cluster" },
  { key: "established", doc: "Whether the definition is established", get: (a) => a.established || "Unknown" },
  { key: "claim", doc: "The claim kind it offers", get: (a) => a.claimKind },
  { key: "composition", doc: "A composition that implements it", get: (a) => a.compositions.map((c) => c.name) },
  { key: "installedby", alias: "configuration", doc: "The configuration that installed it", get: (a) => a.installedBy },
];
const NONE: ApiDef[] = [];

export function Apis() {
  const { data, error } = useLive(getApis);
  const { shown, q, box } = useRowFilter(data?.apis ?? NONE, FIELDS, "APIs");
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
        <Tile label="Composites" c={composites} to={composites.unready ? notReady("category:composite") : "/resources?q=category:composite"} />
        {claims && <Tile label="Claims" c={claimed} to={claimed.unready ? notReady("category:claim") : "/resources?q=category:claim"} />}
      </div>
      {box}
      {shown.length === 0 && <p className="empty">No API matches {q}.</p>}
      {shown.length > 0 && <Table flex={100} cols={["1.3fr", "1.7fr", 108, 116, "2.2fr", ...(claims ? ["1.1fr", "2.2fr"] : []), "1.6fr", "1fr"]}>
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
          {shown.map((a) => (
            <tr key={a.uid} {...rowGo(`/o/${a.uid}`)}>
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
      </Table>}
    </div>
  );
}
