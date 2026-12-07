import { getApis } from "./api";
import { Cond, Counts, Enum, ObjectLink, PageHead, Table } from "./parts";
import { useLive } from "./useLive";

// Apis lists what the platform offers: each definition with the kinds it
// creates, the compositions that implement it and how many of it exist.
export function Apis() {
  const { data, error } = useLive(getApis);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  if (data.apis.length === 0) return <p className="empty">No composite resource definitions exist, or Planespotter may not read them.</p>;
  const claims = data.apis.some((a) => a.claimKind);
  return (
    <div className="page">
      <PageHead title="APIs" hint={`${data.apis.length} composite resource definitions: what this platform offers, what implements each, and how much of it exists`} />
      <Table min={claims ? 1460 : 1140} cols={[170, 0, 140, 116, 164, ...(claims ? [150, 164] : []), 214, 130]}>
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
              <td><Counts c={a.composites} q={`kind:${a.xrKind} group:${a.group}`} /></td>
              {claims && <td title={a.claimKind}>{a.claimKind || <span className="none">–</span>}</td>}
              {claims && <td>{a.claimKind ? <Counts c={a.claims} q={`kind:${a.claimKind} group:${a.group}`} /> : <span className="none">–</span>}</td>}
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
