import { useEffect, useState } from "react";
import { getStatus, type Status } from "./api";
import { Apis } from "./Apis";
import { Detail } from "./Detail";
import { Errors } from "./Errors";
import { List } from "./List";
import { Overview } from "./Overview";
import { Packages } from "./Packages";
import { Label } from "./parts";
import { Link, usePath } from "./router";

// The pages follow how Crossplane is layered: the platform's own health,
// the APIs it offers, the packages behind them, then everything created.
const NAV: [string, string][] = [
  ["/", "Overview"],
  ["/resources", "Resources"],
  ["/apis", "APIs"],
  ["/packages", "Packages"],
  ["/errors", "Errors"],
];

function page(path: string, uid: string, status: Status | null) {
  if (uid) return <Detail key={uid} uid={uid} />;
  switch (path) {
    case "/resources":
      return <List status={status} />;
    case "/apis":
      return <Apis />;
    case "/packages":
      return <Packages />;
    case "/errors":
      return <Errors />;
    default:
      return <Overview />;
  }
}

export function App() {
  const path = usePath();
  const [status, setStatus] = useState<Status | null>(null);
  // lost is when the server stopped answering, or 0 while it answers. What
  // is on screen is from before that moment, and the header has to say so.
  const [lost, setLost] = useState(0);
  useEffect(() => {
    let stop = false;
    const tick = () =>
      getStatus()
        .then((s) => {
          if (stop) return;
          setStatus(s);
          setLost(0);
        })
        .catch(() => !stop && setLost((t) => t || Date.now()));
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
          <Link to="/">
            <svg className="logo" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
              <path d="M21.5 2.5 2.5 10.2l7.2 2.9z" />
              <path className="wing" d="M21.5 2.5 9.7 13.1l1 7.4 3-5.1 4.6 2.6z" />
            </svg>
            Planespotter
          </Link>
        </h1>
        <span className="cluster">{status?.cluster}</span>
        <nav>
          {NAV.map(([to, label]) => (
            <Link key={to} to={to} className={path === to || (uid && to === "/resources") ? "on" : ""}><Label>{label}</Label></Link>
          ))}
        </nav>
        <StatusBadge status={status} lost={lost} />
      </header>
      {page(path, uid, status)}
    </div>
  );
}

// StatusBadge says whether what the pages show is the whole cluster yet.
function StatusBadge({ status, lost }: { status: Status | null; lost: number }) {
  if (lost)
    return (
      <span className="sync lost" role="status" title="Planespotter's server is not answering. What is shown is from before it stopped, and is not being updated.">
        <i className="dot unhealthy" />
        not connected · last answer {new Date(lost).toLocaleTimeString()}
      </span>
    );
  if (!status) return <span className="sync"><i className="dot" />connecting</span>;
  const k = status.kinds;
  const done = (k.synced ?? 0) + (k.forbidden ?? 0) + (k.failed ?? 0);
  const gaps = (k.forbidden ?? 0) + (k.failed ?? 0);
  const ready = status.state === "ready";
  return (
    <span className="sync" title={ready ? "Every kind is synced and followed live. Objects are everything read: resources, and the packages, definitions, compositions and configs behind them" : "Still reading the cluster; counts are incomplete"}>
      <i className={`dot ${ready ? "healthy" : ""}`} />
      {ready
        ? `live · ${status.objects.toLocaleString()} objects · ${status.kindTotal} kinds`
        : `${status.state} · ${done}/${status.kindTotal} kinds · ${status.objects.toLocaleString()} objects`}
      {gaps > 0 && <Link to="/#not-shown" title="Kinds Planespotter may not read; see the end of the overview"> · {gaps} not shown</Link>}
    </span>
  );
}
