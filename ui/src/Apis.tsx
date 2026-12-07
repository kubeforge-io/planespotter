import { getApis } from "./api";
import { Cond, CountLink, ObjectLink } from "./parts";
import { useLive } from "./useLive";

// Apis lists what the platform offers: each definition with the kinds it
// creates, the compositions that implement it and how many of it exist.
export function Apis() {
  const { data, error } = useLive(getApis);
  if (error && !data) return <p className="error">{error}</p>;
  if (!data) return <p className="empty">Loading</p>;
  if (data.apis.length === 0) return <p className="empty">No composite resource definitions exist, or Planespotter may not read them.</p>;
  return (
    <div className="detail">
      <p className="count">{data.apis.length} APIs defined by composite resource definitions</p>
      <table className="auto">
        <thead>
          <tr>
            <th>Composite kind</th>
            <th>Group</th>
            <th>Scope</th>
            <th>Established</th>
            <th>Composites</th>
            <th>Claim kind</th>
            <th>Claims</th>
            <th>Compositions</th>
            <th>From</th>
          </tr>
        </thead>
        <tbody>
          {data.apis.map((a) => (
            <tr key={a.uid}>
              <td><ObjectLink o={{ ...a, name: a.xrKind }} kind={false} /></td>
              <td className="dim">{a.group} {a.versions?.join(", ")}</td>
              <td>{a.scope || "Cluster"}</td>
              <td><Cond v={a.established} /></td>
              <td><CountLink c={a.composites} q={`kind:${a.xrKind} group:${a.group}`} /></td>
              <td>{a.claimKind}</td>
              <td>{a.claimKind && <CountLink c={a.claims} q={`kind:${a.claimKind} group:${a.group}`} />}</td>
              <td>
                {a.compositions.length === 0 && <span className="cond False">none</span>}
                {a.compositions.map((c) => (
                  <div key={c.uid}><ObjectLink o={c} kind={false} /></div>
                ))}
              </td>
              <td className="dim">{a.installedBy}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
