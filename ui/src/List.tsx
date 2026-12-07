import { useCallback, useEffect, useState } from "react";
import { getObjects, type Page, type Row, type Status } from "./api";
import { useRevision } from "./live";
import { Link } from "./router";

const FACETS: { field: string; key: string; title: string }[] = [
  { field: "state", key: "state", title: "State" },
  { field: "role", key: "role", title: "Role" },
  { field: "kind", key: "kind", title: "Kind" },
  { field: "namespace", key: "ns", title: "Namespace" },
];
const FACET_ROWS = 12;

function useQueryParam(): [string, (q: string) => void] {
  const read = () => new URLSearchParams(location.search).get("q") ?? "";
  const [q, setQ] = useState(read);
  useEffect(() => {
    const onPop = () => setQ(read());
    addEventListener("popstate", onPop);
    return () => removeEventListener("popstate", onPop);
  }, []);
  const set = useCallback((next: string) => {
    const url = new URL(location.href);
    if (next) url.searchParams.set("q", next);
    else url.searchParams.delete("q");
    history.pushState(null, "", url);
    setQ(next);
  }, []);
  return [q, set];
}

export function age(created: number): string {
  if (!created) return "";
  const s = Math.max(0, Date.now() / 1000 - created);
  if (s < 120) return `${Math.floor(s)}s`;
  if (s < 7200) return `${Math.floor(s / 60)}m`;
  if (s < 172800) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

// term quotes a value when the query grammar needs it.
const term = (key: string, value: string) => `${key}:${/[\s"]/.test(value) ? JSON.stringify(value) : value}`;

export function List(_: { status: Status | null }) {
  const [q, setQ] = useQueryParam();
  const [draft, setDraft] = useState(q);
  const [page, setPage] = useState<Page | null>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [error, setError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);

  useEffect(() => setDraft(q), [q]);

  // Refetch on a new query and when the cluster changes, unless more pages
  // have been loaded: replacing those under the reader would lose their place.
  const rev = useRevision();
  const paged = rows.length > 100;
  useEffect(() => {
    const ctl = new AbortController();
    getObjects(q, undefined, ctl.signal)
      .then((p) => {
        setPage(p);
        setRows(p.rows);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [q, paged ? 0 : rev]);

  const more = () => {
    if (!page?.nextCursor) return;
    setLoadingMore(true);
    getObjects(q, page.nextCursor)
      .then((p) => {
        setPage(p);
        setRows((r) => [...r, ...p.rows]);
      })
      .catch((e) => setError(e.message))
      .finally(() => setLoadingMore(false));
  };

  const toggle = (key: string, value: string) => {
    const t = term(key, value);
    const parts = q.split(/\s+/).filter(Boolean);
    setQ((parts.includes(t) ? parts.filter((p) => p !== t) : [...parts, t]).join(" "));
  };

  return (
    <>
      <form
        className="search"
        onSubmit={(e) => {
          e.preventDefault();
          setQ(draft.trim());
        }}
      >
        <input
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder="Filter: state:unhealthy kind:Bucket ns:team-a -role:claim error:<id> name-substring"
          spellCheck={false}
          autoFocus
          aria-label="Filter"
        />
        <button type="submit">Filter</button>
        {q && (
          <button type="button" className="quiet" onClick={() => setQ("")}>
            Clear
          </button>
        )}
      </form>
      {error && <p className="error">{error}</p>}
      <div className="body">
        <aside>
          {FACETS.map((f) => (
            <Facet
              key={f.field}
              title={f.title}
              counts={page?.facets[f.field] ?? {}}
              active={(v) => q.split(/\s+/).includes(term(f.key, v))}
              onPick={(v) => toggle(f.key, v)}
            />
          ))}
        </aside>
        <main>
          <p className="count">
            {page ? `${page.total.toLocaleString()} resources` : "Loading"}
            {page && rows.length < page.total ? `, showing ${rows.length.toLocaleString()}` : ""}
          </p>
          <table>
            <thead>
              <tr>
                <th>State</th>
                <th>Kind</th>
                <th>Namespace</th>
                <th>Name</th>
                <th>Synced</th>
                <th>Ready</th>
                <th>Message</th>
                <th>Age</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.uid}>
                  <td>
                    <span className={`state ${r.state}`}>{r.state}</span>
                    {r.paused && <span className="state paused">paused</span>}
                  </td>
                  <td title={r.apiVersion}>{r.kind}</td>
                  <td>{r.namespace}</td>
                  <td className="name">
                    <Link to={`/o/${r.uid}`}>{r.name}</Link>
                  </td>
                  <td className={`cond ${r.synced}`}>{r.synced}</td>
                  <td className={`cond ${r.ready}`}>{r.ready}</td>
                  <td className="msg" title={r.summary}>
                    {r.error && (
                      <button className="quiet same" title="Show every resource failing this way" onClick={() => setQ(`error:${r.error}`)}>
                        same error
                      </button>
                    )}
                    {r.summary}
                  </td>
                  <td>{age(r.created)}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {page && rows.length === 0 && <p className="empty">Nothing matches.</p>}
          {page?.nextCursor && (
            <button className="more" onClick={more} disabled={loadingMore}>
              {loadingMore ? "Loading" : "Load more"}
            </button>
          )}
        </main>
      </div>
    </>
  );
}

function Facet(props: { title: string; counts: Record<string, number>; active: (v: string) => boolean; onPick: (v: string) => void }) {
  const [all, setAll] = useState(false);
  const entries = Object.entries(props.counts)
    .filter(([v]) => v !== "")
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (entries.length === 0) return null;
  const visible = all ? entries : entries.slice(0, FACET_ROWS);
  return (
    <section>
      <h2>{props.title}</h2>
      <ul>
        {visible.map(([v, n]) => (
          <li key={v}>
            <button className={props.active(v) ? "on" : ""} onClick={() => props.onPick(v)} title={v}>
              <span>{v}</span>
              <span className="n">{n.toLocaleString()}</span>
            </button>
          </li>
        ))}
      </ul>
      {entries.length > FACET_ROWS && (
        <button className="quiet" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${entries.length}`}
        </button>
      )}
    </section>
  );
}
