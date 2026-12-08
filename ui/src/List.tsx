import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { getFilterKeys, getFilterValues, getObjects, NOT_READY, type FilterKey, type Page, type Row, type Status } from "./api";
import { Filter } from "./Filter";
import { useRevision } from "./live";
import { Ago, Bar, CATEGORIES, Cond, group, rowGo, State, Table } from "./parts";
import { arrivedBy, leftAt, Link } from "./router";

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

// kept is the list as its reader left it: the rows loaded so far and how
// far down they had scrolled. Opening a resource and coming back returns
// to that row, not to the top of the first page.
const kept = new Map<string, { page: Page; rows: Row[]; y: number }>();

export function List(_: { status: Status | null }) {
  const [q, setQ] = useQueryParam();
  // Only going back restores; following a link to the list starts afresh.
  const [was] = useState(() => (arrivedBy === "history" ? kept.get(q) : undefined));
  const [page, setPage] = useState<Page | null>(was?.page ?? null);
  const [rows, setRows] = useState<Row[]>(was?.rows ?? []);
  const restored = useRef(!!was);
  const now = useRef({ q, page, rows });
  now.current = { q, page, rows };
  useLayoutEffect(() => {
    // After the browser's own attempt, which comes too early: the rows
    // are not on the page yet when it tries.
    if (was) {
      scrollTo(0, was.y);
      requestAnimationFrame(() => scrollTo(0, was.y));
    }
    return () => {
      const { q, page, rows } = now.current;
      if (page) kept.set(q, { page, rows, y: leftAt >= 0 ? leftAt : scrollY });
    };
  }, []);
  const [error, setError] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const [keys, setKeys] = useState<FilterKey[]>([]);
  useEffect(() => void getFilterKeys().then(setKeys).catch(() => {}), []);

  // Refetch on a new query and when the cluster changes, unless more pages
  // have been loaded: replacing those under the reader would lose their place.
  const rev = useRevision();
  const asked = useRef<string | null>(null);
  useEffect(() => {
    // What was restored is shown as it was left; the next change in the
    // cluster or in the filter fetches again.
    if (restored.current) {
      restored.current = false;
      asked.current = q;
      return;
    }
    // The cluster changed but the filter did not: with more pages loaded,
    // leave them alone, or the reader loses their place.
    if (asked.current === q && now.current.rows.length > 100) return;
    asked.current = q;
    const ctl = new AbortController();
    getObjects(q, undefined, ctl.signal)
      .then((p) => {
        setPage(p);
        setRows(p.rows);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
  }, [q, rev]);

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
        <Sidebar page={page} q={q} toggle={toggle} clear={(key) => setQ(words(q).filter((w) => !new RegExp(`^-?(${key}${key === "ns" ? "|namespace" : ""}):`).test(w)).join(" "))} />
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

// The sidebar is how a list of a hundred thousand resources is cut down,
// so it is ordered the way the question is asked: what kind of thing, is
// it well, whose is it, and then Crossplane's own cuts: which provider
// reconciles it, which composition it was made from.
//
// Every section answers "what would I get": its counts leave its own
// filter out, so with one namespace chosen the others are still there to
// add or to switch to. Beside each count, in red, is how many of those are
// not ready, which is what says where to look.
type Toggle = (key: string, value: string) => void;

const STATES: { id: string; hint: string }[] = [
  { id: "unhealthy", hint: "A condition that decides its health is False" },
  { id: "unknown", hint: "Not ready yet, and nothing says why: still being created, or not reconciled" },
  { id: "deleting", hint: "Has a deletion timestamp" },
  { id: "inactive", hint: "Switched off on purpose: an old package revision, a definition nobody activated" },
  { id: "healthy", hint: "Nothing that decides its health is False" },
];

function Sidebar({ page, q, toggle, clear }: { page: Page | null; q: string; toggle: Toggle; clear: (key: string) => void }) {
  if (!page) return <aside className="facets" />;
  const f = page.facets, u = page.unready ?? {};
  const any = (key: string) => words(q).some((w) => new RegExp(`^-?(${key}${key === "ns" ? "|namespace" : ""}):`).test(w));
  return (
    <aside className="facets" aria-label="Narrow the list">
      <p className="key" aria-hidden="true"><b>not ready</b> total</p>
      <Categories page={page} q={q} toggle={toggle} active={any("category") || any("kind")} clear={() => { clear("category|kind"); }} />
      <Section title="State" active={any("state")} clear={() => clear("state")}>
        <ul>
          {STATES.filter((s) => f.state?.[s.id]).map((s) => (
            <li key={s.id}>
              <button className={`${has(q, "state", s.id) ? "on" : ""} state-${s.id}`} onClick={() => toggle("state", s.id)} title={s.hint}>
                <i className={`dot ${s.id}`} />
                <span>{s.id}</span>
                <span className="n">{f.state[s.id].toLocaleString()}</span>
              </button>
            </li>
          ))}
        </ul>
      </Section>
      <Values title="Namespace" hint="Cluster-scoped resources have none" k="ns" counts={f.namespace} unready={u.namespace} q={q} toggle={toggle} clear={clear} />
      <Values title="Provider" hint="The provider that reconciles a managed resource" k="provider" counts={f.provider} unready={u.provider} q={q} toggle={toggle} clear={clear} closed />
      <Values title="Composition" hint="The composition a composite resource was made from" k="composition" counts={f.composition} unready={u.composition} q={q} toggle={toggle} clear={clear} closed />
      <Values title="Provider config" hint="The provider config a managed resource uses" k="providerconfig" counts={f.providerconfig} unready={u.providerconfig} q={q} toggle={toggle} clear={clear} closed />
    </aside>
  );
}

// Section is one way of narrowing the list. It can be folded away, and
// says when it is narrowing, with the way back.
function Section({ title, hint, count, active, clear, closed, children }: { title: string; hint?: string; count?: number; active: boolean; clear: () => void; closed?: boolean; children: React.ReactNode }) {
  const [flipped, setFlipped] = useState(false);
  const open = active || flipped !== !closed;
  return (
    <section className={active ? "active" : ""}>
      <h3>
        <button className="fold" aria-expanded={open} onClick={() => setFlipped(!flipped)} title={hint} disabled={active}>
          <span className="tw-arrow">{open ? "▾" : "▸"}</span>
          {title}
          {!open && count !== undefined && <span className="n">{count}</span>}
        </button>
        {active && <button className="quiet" onClick={clear}>clear</button>}
      </h3>
      {open && children}
    </section>
  );
}

// Count is a total and, when some of it is not ready, how many.
function Count({ n, bad }: { n: number; bad?: number }) {
  return (
    <span className="n">
      {bad ? <b title={`${bad.toLocaleString()} of ${n.toLocaleString()} not ready`}>{bad.toLocaleString()}</b> : null}
      {n.toLocaleString()}
    </span>
  );
}

// Values lists the values of one key, the ones with most resources first.
function Values(props: { title: string; hint: string; k: string; counts?: Record<string, number>; unready?: Record<string, number>; q: string; toggle: Toggle; clear: (key: string) => void; closed?: boolean }) {
  const [all, setAll] = useState(false);
  const entries = Object.entries(props.counts ?? {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  if (entries.length === 0) return null;
  const on = (v: string) => has(props.q, props.k, v);
  // What is chosen is always shown, however far down the list it is.
  const visible = all ? entries : [...entries.slice(0, FACET_ROWS), ...entries.slice(FACET_ROWS).filter(([v]) => on(v))];
  const max = entries[0][1];
  return (
    <Section title={props.title} hint={props.hint} count={entries.length} active={entries.some(([v]) => on(v))} clear={() => props.clear(props.k)} closed={props.closed}>
      <ul>
        {visible.map(([v, n]) => (
          <li key={v}>
            <button className={on(v) ? "on" : ""} onClick={() => props.toggle(props.k, v)} title={v}>
              <i className="fill" style={{ width: `${(n / max) * 100}%` }} />
              <span className="mono">{v}</span>
              <Count n={n} bad={props.unready?.[v]} />
            </button>
          </li>
        ))}
      </ul>
      {entries.length > visible.length || all ? (
        <button className="quiet showall" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${entries.length}`}
        </button>
      ) : null}
    </Section>
  );
}

// Categories is Crossplane's own grouping, with the kinds inside each: a
// Bucket is found under managed resources, a ProviderRevision under
// packages. A category opens when it is chosen, or by its arrow.
function Categories({ page, q, toggle, active, clear }: { page: Page; q: string; toggle: Toggle; active: boolean; clear: () => void }) {
  const [opened, setOpened] = useState<Set<string>>(new Set());
  const [all, setAll] = useState<Set<string>>(new Set());
  const counts = page.facets.category ?? {}, bad = page.unready?.category ?? {}, badKind = page.unready?.kind ?? {};
  const kinds = new Map<string, [string, number][]>();
  for (const [k, n] of Object.entries(page.facets.kind ?? {})) {
    const [cat, kind] = k.split("/");
    kinds.set(cat, [...(kinds.get(cat) ?? []), [kind, n]]);
  }
  const present = CATEGORIES.filter((c) => counts[c.id]);
  if (present.length === 0) return null;
  const flip = (set: Set<string>, put: (s: Set<string>) => void, id: string) => {
    const n = new Set(set);
    if (!n.delete(id)) n.add(id);
    put(n);
  };
  return (
    <Section title="In Crossplane" hint="What a resource is in Crossplane's model. Filter key: category" active={active} clear={clear}>
      <ul>
        {present.map((c) => {
          const on = has(q, "category", c.id);
          const mine = (kinds.get(c.id) ?? []).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
          const open = opened.has(c.id) !== (on || mine.some(([k]) => has(q, "kind", k)));
          const visible = all.has(c.id) ? mine : [...mine.slice(0, FACET_ROWS), ...mine.slice(FACET_ROWS).filter(([k]) => has(q, "kind", k))];
          return (
            <li key={c.id}>
              <div className="cat">
                <button className="twisty" aria-expanded={open} aria-label={`${open ? "Hide" : "Show"} the kinds of ${c.many}`} title={`${mine.length} ${mine.length === 1 ? "kind" : "kinds"}`} onClick={() => flip(opened, setOpened, c.id)}>
                  {open ? "▾" : "▸"}
                </button>
                <button className={on ? "on" : ""} onClick={() => toggle("category", c.id)} title={c.hint}>
                  <span>{c.many}</span>
                  <Count n={counts[c.id]} bad={bad[c.id]} />
                </button>
              </div>
              {open && (
                <ul className="kinds">
                  {visible.map(([k, n]) => (
                    <li key={k}>
                      <button className={has(q, "kind", k) ? "on" : ""} onClick={() => toggle("kind", k)} title={k}>
                        <span>{k}</span>
                        <Count n={n} bad={badKind[`${c.id}/${k}`]} />
                      </button>
                    </li>
                  ))}
                  {mine.length > FACET_ROWS && (
                    <li>
                      <button className="quiet showall" onClick={() => flip(all, setAll, c.id)}>{all.has(c.id) ? "Show fewer" : `Show all ${mine.length} kinds`}</button>
                    </li>
                  )}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </Section>
  );
}
