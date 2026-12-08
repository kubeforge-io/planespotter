import { useCallback, useEffect, useRef, useState } from "react";
import { getObjects, type Page, type Row, type Status } from "./api";
import { useRevision } from "./live";
import { Ago, Bar, Cond, group, State, Table } from "./parts";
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

  // "/" reaches the filter from anywhere on the page, as in most consoles.
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.target instanceof HTMLInputElement) return;
      e.preventDefault();
      input.current?.focus();
    };
    addEventListener("keydown", on);
    return () => removeEventListener("keydown", on);
  }, []);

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
          ref={input}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder="Filter by name, or kind:Bucket ns:team-a state:unhealthy provider:provider-aws composition:… -role:claim   ( / )"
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
        <aside className="facets">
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
          <Summary page={page} shown={rows.length} />
          <Table min={980} cols={[116, "15%", "10%", "22%", 86, 78, 70, 0, 62]}>
            <thead>
              <tr>
                <th>State</th>
                <th>Kind</th>
                <th>Namespace</th>
                <th>Name</th>
                <th>Synced</th>
                <th>Ready</th>
                <th title="How long its Ready condition has been what it is now">Since</th>
                <th>Message</th>
                <th title="Time since it was created">Age</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.uid}>
                  <td><State s={r.state} paused={r.paused} /></td>
                  <td className="kind" title={`${r.kind}.${group(r.apiVersion)}`}>
                    {r.kind}
                    <span className="dim">{group(r.apiVersion)}</span>
                  </td>
                  <td title={r.namespace}>{r.namespace || <span className="none" title="Cluster-scoped">–</span>}</td>
                  <td className="mono" title={r.name}>
                    <Link to={`/o/${r.uid}`}>{r.name}</Link>
                  </td>
                  <td><Cond v={r.synced} /></td>
                  <td><Cond v={r.ready} /></td>
                  <td className="dim">{r.state === "healthy" ? "" : <Ago t={r.since} />}</td>
                  <td className="msg" title={r.summary}>
                    <div className="msgcell">
                      <span>{r.summary}</span>
                      {r.error && (
                        <button className="quiet" title="Show every resource failing this way" onClick={() => setQ(`error:${r.error}`)}>
                          similar
                        </button>
                      )}
                    </div>
                  </td>
                  <td className="dim"><Ago t={r.created} /></td>
                </tr>
              ))}
            </tbody>
          </Table>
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

// Summary says how what the filter matches is doing, before any row is read.
function Summary({ page, shown }: { page: Page | null; shown: number }) {
  if (!page) return <p className="count">Loading</p>;
  const st = page.facets.state ?? {};
  const healthy = st.healthy ?? 0, bad = page.total - healthy;
  return (
    <div className="strip">
      <span className="big">{page.total.toLocaleString()}</span>
      <span>{page.total === 1 ? "resource" : "resources"}</span>
      {page.total > 0 && <Bar total={page.total} bad={bad} />}
      {page.total > 0 && (
        <span className="dim">
          {bad === 0 ? "all healthy" : <><b className="bad">{bad.toLocaleString()} not healthy</b> · {healthy.toLocaleString()} healthy</>}
        </span>
      )}
      {shown < page.total && <span className="dim push">showing the first {shown.toLocaleString()}</span>}
    </div>
  );
}

function Facet(props: { title: string; counts: Record<string, number>; active: (v: string) => boolean; onPick: (v: string) => void }) {
  const [all, setAll] = useState(false);
  const entries = Object.entries(props.counts)
    .filter(([v]) => v !== "")
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (entries.length === 0) return null;
  const visible = all ? entries : entries.slice(0, FACET_ROWS);
  const max = entries[0][1];
  return (
    <section>
      <h3 className="label">{props.title}</h3>
      <ul>
        {visible.map(([v, n]) => (
          <li key={v}>
            <button className={props.active(v) ? "on" : ""} onClick={() => props.onPick(v)} title={v}>
              <i className="fill" style={{ width: `${(n / max) * 100}%` }} />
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
