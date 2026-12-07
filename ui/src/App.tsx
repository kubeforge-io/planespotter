import { useEffect, useState } from "react";
import { getStatus, type Status } from "./api";
import { Detail } from "./Detail";
import { Errors } from "./Errors";
import { List } from "./List";
import { Link, usePath } from "./router";

export function App() {
  const path = usePath();
  const [status, setStatus] = useState<Status | null>(null);
  useEffect(() => {
    let stop = false;
    const tick = () =>
      getStatus()
        .then((s) => !stop && setStatus(s))
        .catch(() => {});
    tick();
    const id = setInterval(tick, 3000);
    return () => {
      stop = true;
      clearInterval(id);
    };
  }, []);

  const uid = path.startsWith("/o/") ? decodeURIComponent(path.slice(3)) : "";
  return (
    <div className="app">
      <header>
        <h1>
          <Link to="/">Planespotter</Link>
        </h1>
        <span className="cluster">{status?.cluster}</span>
        <nav>
          <Link to="/" className={path === "/" ? "on" : ""}>Resources</Link>
          <Link to="/errors" className={path === "/errors" ? "on" : ""}>Errors</Link>
        </nav>
        <StatusBadge status={status} />
      </header>
      {uid ? <Detail key={uid} uid={uid} /> : path === "/errors" ? <Errors /> : <List status={status} />}
    </div>
  );
}

function StatusBadge({ status }: { status: Status | null }) {
  if (!status) return <span className="badge">connecting</span>;
  const k = status.kinds;
  const done = (k.synced ?? 0) + (k.forbidden ?? 0) + (k.failed ?? 0);
  const problems = [k.forbidden ? `${k.forbidden} forbidden` : "", k.failed ? `${k.failed} failing` : ""].filter(Boolean);
  return (
    <span className={`badge ${status.state}`}>
      {status.state === "ready"
        ? `${status.objects.toLocaleString()} resources, ${status.kindTotal} kinds`
        : `${status.state}: ${done}/${status.kindTotal} kinds, ${status.objects.toLocaleString()} resources`}
      {problems.length > 0 && <em> ({problems.join(", ")})</em>}
    </span>
  );
}
