import { useCallback, useEffect, useState } from "react";
import { getFilterKeys, getFilterValues, getObjects, NOT_READY, type FilterKey, type Page, type Row, type Status } from "./api";
import { Filter } from "./Filter";
import { useRevision } from "./live";
import { Ago, Bar, CATEGORIES, Cond, group, rowGo, State, Table } from "./parts";
import { Link } from "./router";

const FACET_ROWS = 10;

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
const words = (q: string) => q.split(/\s+/).filter(Boolean);
// A filter can spell namespace either way; a facet has to recognise both.
const has = (q: string, key: string, value: string) => words(q).some((w) => w === term(key, value) || (key === "ns" && w === term("namespace", value)));

export function List(_: { status: Status | null }) {
  const [q, setQ] = useQueryParam();
  const [page, setPage] = useState<Page | null>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [error, setError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const [keys, setKeys] = useState<FilterKey[]>([]);
  useEffect(() => void getFilterKeys().then(setKeys).catch(() => {}), []);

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
    setQ((has(q, key, value) ? words(q).filter((w) => w !== t && !(key === "ns" && w === term("namespace", value))) : [...words(q), t]).join(" "));
  };
  // setState replaces whatever the filter says about state.
  const setState = (s: string) => setQ([...words(q).filter((w) => !/^-?state:/.test(w)), ...words(s)].join(" "));

  return (
    <>
      <Filter value={q} onApply={setQ} keys={keys} values={getFilterValues} noun="resources" autoFocus />
      {error && <p className="error">{error}</p>}
      <div className="body">
        <aside className="facets">
          <Facet title="State" counts={page?.facets.state ?? {}} active={(v) => has(q, "state", v)} onPick={(v) => toggle("state", v)} />
          <Categories page={page} q={q} toggle={toggle} />
          <Facet title="Namespace" counts={page?.facets.namespace ?? {}} active={(v) => has(q, "ns", v)} onPick={(v) => toggle("ns", v)} />
        </aside>
        <main>
          <Summary page={page} shown={rows.length} q={q} setState={setState} />
          <Table cols={[112, "3fr", "1.8fr", "2.6fr", 82, 82, 62, "2.6fr", 58]}>
            <thead>
              <tr>
                <th>State</th>
                <th>Name</th>
                <th>Namespace</th>
                <th>Kind</th>
                <th>Synced</th>
                <th>Ready</th>
                <th title="How long it has been in the state it is in: when the condition that decides it last changed">Since</th>
                <th>Message</th>
                <th title="Time since it was created">Age</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.uid} {...rowGo(`/o/${r.uid}`)}>
                  <td><State s={r.state} paused={r.paused} /></td>
                  <td className="mono name" title={r.name}>
                    <Link to={`/o/${r.uid}`}>{r.name}</Link>
                  </td>
                  <td title={r.namespace}>{r.namespace || <span className="none" title="Cluster-scoped">–</span>}</td>
                  <td className="kind" title={`${r.kind}.${group(r.apiVersion)}`}>
                    {r.kind}
                    <span className="dim">{group(r.apiVersion)}</span>
                  </td>
                  <td><Cond v={r.synced} /></td>
                  <td><Cond v={r.ready} /></td>
                  <td className={r.state === "unhealthy" || r.state === "unknown" ? "" : "dim"}><Ago t={r.since} /></td>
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
          {page && rows.length === 0 && (
            <p className="empty">
              Nothing matches. {q && <button className="quiet" onClick={() => setQ("")}>Clear the filter</button>}
            </p>
          )}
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

// Summary says how what the filter matches is doing, before any row is
// read, and is the one click from everything to what needs attention.
function Summary({ page, shown, q, setState }: { page: Page | null; shown: number; q: string; setState: (s: string) => void }) {
  if (!page) return <p className="count">Loading</p>;
  const st = page.facets.state ?? {};
  const healthy = st.healthy ?? 0, bad = (st.unhealthy ?? 0) + (st.unknown ?? 0);
  const on = words(q).filter((w) => /^-?state:/.test(w)).join(" ");
  return (
    <div className="strip">
      <span className="big">{page.total.toLocaleString()}</span>
      <span>{page.total === 1 ? "resource" : "resources"}</span>
      {page.total > 0 && !on && <Bar total={healthy + bad} bad={bad} />}
      {page.total > 0 && !on && (
        <span className="dim">
          {bad === 0 ? "none of them has a problem" : <><b className="bad">{bad.toLocaleString()} not ready</b> · {healthy.toLocaleString()} healthy</>}
        </span>
      )}
      <span className="seg push" role="group" aria-label="Which resources to list">
        <button className={on === "" ? "on" : ""} onClick={() => setState("")}>All</button>
        <button className={on === NOT_READY ? "on" : ""} onClick={() => setState(NOT_READY)} title="Unhealthy, or not ready yet">Not ready</button>
        <button className={on === "state:healthy" ? "on" : ""} onClick={() => setState("state:healthy")}>Healthy</button>
      </span>
      {shown < page.total && <span className="dim">first {shown.toLocaleString()} shown</span>}
    </div>
  );
}

// Categories is Crossplane's own grouping, with the kinds inside each: a
// Bucket is found under managed resources, a ProviderRevision under
// packages. A category opens when it is filtered on, or by its arrow.
function Categories({ page, q, toggle }: { page: Page | null; q: string; toggle: (key: string, value: string) => void }) {
  const [opened, setOpened] = useState<Set<string>>(new Set());
  const [all, setAll] = useState<Set<string>>(new Set());
  const counts = page?.facets.category ?? {};
  const kinds = new Map<string, [string, number][]>();
  for (const [k, n] of Object.entries(page?.facets.kind ?? {})) {
    const [cat, kind] = k.split("/");
    kinds.set(cat, [...(kinds.get(cat) ?? []), [kind, n]]);
  }
  const present = CATEGORIES.filter((c) => counts[c.id]);
  if (present.length === 0) return null;
  const max = Math.max(...present.map((c) => counts[c.id]));
  const flip = (set: Set<string>, put: (s: Set<string>) => void, id: string) => {
    const n = new Set(set);
    if (!n.delete(id)) n.add(id);
    put(n);
  };
  return (
    <section>
      <h3 className="label">In Crossplane</h3>
      <ul>
        {present.map((c) => {
          const active = has(q, "category", c.id);
          const mine = (kinds.get(c.id) ?? []).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
          const open = opened.has(c.id) !== (active || mine.some(([k]) => has(q, "kind", k)) || present.length === 1);
          const visible = all.has(c.id) ? mine : mine.slice(0, FACET_ROWS);
          return (
            <li key={c.id}>
              <div className="cat">
                <button className="twisty" aria-expanded={open} aria-label={`${open ? "Hide" : "Show"} the kinds of ${c.many}`} onClick={() => flip(opened, setOpened, c.id)}>
                  {open ? "▾" : "▸"}
                </button>
                <button className={active ? "on" : ""} onClick={() => toggle("category", c.id)} title={c.hint}>
                  <i className="fill" style={{ width: `${(counts[c.id] / max) * 100}%` }} />
                  <span>{c.many}</span>
                  <span className="n">{counts[c.id].toLocaleString()}</span>
                </button>
              </div>
              {open && (
                <ul className="kinds">
                  {visible.map(([k, n]) => (
                    <li key={k}>
                      <button className={has(q, "kind", k) ? "on" : ""} onClick={() => toggle("kind", k)} title={k}>
                        <span>{k}</span>
                        <span className="n">{n.toLocaleString()}</span>
                      </button>
                    </li>
                  ))}
                  {mine.length > FACET_ROWS && (
                    <li>
                      <button className="quiet" onClick={() => flip(all, setAll, c.id)}>{all.has(c.id) ? "Show fewer" : `Show all ${mine.length} kinds`}</button>
                    </li>
                  )}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </section>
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
