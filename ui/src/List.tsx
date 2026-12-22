import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { getFacets, getFilterKeys, getFilterValues, getObjects, NOT_READY, type FilterKey, type Page, type Row, type Status } from "./api";
import { Filter } from "./Filter";
import { useRevision } from "./live";
import { Ago, Bar, CATEGORIES, Cond, group, Num, rowGo, State, Table } from "./parts";
import { arrivedBy, leftAt, Link } from "./router";
import { useLive } from "./useLive";

const FACET_ROWS = 10;

// useUrlParam keeps one value in the address, so that what is on screen
// can be linked to and returned to.
function useUrlParam(name: string): [string, (q: string) => void] {
  const read = () => new URLSearchParams(location.search).get(name) ?? "";
  const [q, setQ] = useState(read);
  useEffect(() => {
    const onPop = () => setQ(read());
    addEventListener("popstate", onPop);
    return () => removeEventListener("popstate", onPop);
  }, []);
  const set = useCallback((next: string) => {
    const url = new URL(location.href);
    if (next) url.searchParams.set(name, next);
    else url.searchParams.delete(name);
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
  const [q, setQ] = useUrlParam("q");
  const [sort, setSort] = useUrlParam("sort");
  // ask is what the rows on screen are the answer to: the filter and the order.
  const ask = `${sort}\n${q}`;
  // Only going back restores; following a link to the list starts afresh.
  const [was] = useState(() => (arrivedBy === "history" ? kept.get(ask) : undefined));
  const [page, setPage] = useState<Page | null>(was?.page ?? null);
  const [rows, setRows] = useState<Row[]>(was?.rows ?? []);
  const restored = useRef(!!was);
  const now = useRef({ ask, page, rows });
  now.current = { ask, page, rows };
  useLayoutEffect(() => {
    // After the browser's own attempt, which comes too early: the rows
    // are not on the page yet when it tries.
    if (was) {
      scrollTo(0, was.y);
      requestAnimationFrame(() => scrollTo(0, was.y));
    }
    return () => {
      const { ask, page, rows } = now.current;
      if (page) kept.set(ask, { page, rows, y: leftAt >= 0 ? leftAt : scrollY });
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
  // shownFor is the filter the rows on screen answer.
  const shownFor = useRef<string | null>(was ? ask : null);
  useEffect(() => {
    // What was restored is shown as it was left; the next change in the
    // cluster or in the filter fetches again.
    if (restored.current) {
      restored.current = false;
      asked.current = ask;
      return;
    }
    // The cluster changed but the filter did not: with more pages loaded,
    // leave them alone, or the reader loses their place.
    if (asked.current === ask && now.current.rows.length > 100) return;
    asked.current = ask;
    const ctl = new AbortController();
    getObjects(q, undefined, ctl.signal, sort)
      .then((p) => {
        shownFor.current = ask;
        setPage(p);
        setRows(p.rows);
        setError("");
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        setError(e.message);
        // The rows on screen answered another filter; they are not this one's.
        if (asked.current !== shownFor.current) {
          setPage(null);
          setRows([]);
        }
      });
    return () => ctl.abort();
  }, [ask, rev]);

  const more = () => {
    if (!page?.nextCursor) return;
    setLoadingMore(true);
    getObjects(q, page.nextCursor, undefined, sort)
      .then((p) => {
        setPage(p);
        setRows((r) => [...r, ...p.rows]);
      })
      .catch((e) => setError(e.message))
      .finally(() => setLoadingMore(false));
  };

  // Everything there is, whatever the filter: what the sidebar lists and
  // the order it lists it in. The filter only changes the counts.
  const all = useLive((signal) => getFacets("", signal)).data;

  const toggle = (key: string, value: string) => {
    const t = term(key, value);
    let rest = words(q);
    // A kind is a narrower choice of the same thing a category is, so
    // choosing at one level replaces what was chosen at the other. Left
    // together they would have to both hold, and usually nothing does.
    if (key === "kind") rest = rest.filter((w) => !/^-?category:/.test(w));
    if (key === "category") rest = rest.filter((w) => !/^-?kind:/.test(w));
    setQ((has(q, key, value) ? rest.filter((w) => w !== t && !(key === "ns" && w === term("namespace", value))) : [...rest, t]).join(" "));
  };
  // setState replaces whatever the filter says about state.
  const setState = (s: string) => setQ([...words(q).filter((w) => !/^-?state:/.test(w)), ...words(s)].join(" "));

  return (
    <>
      <Filter value={q} onApply={setQ} keys={keys} values={getFilterValues} noun="resources" autoFocus />
      {error && (
        <p className="error" role="alert">
          {error} {q && <button className="quiet" onClick={() => setQ("")}>Clear the filter</button>}
        </p>
      )}
      <div className="body">
        <Sidebar page={page ?? (error ? all : null)} all={all} q={q} toggle={toggle} clear={(key) => setQ(words(q).filter((w) => !new RegExp(`^-?(${key}${key === "ns" ? "|namespace" : ""}):`).test(w)).join(" "))} />
        <main>
          <Summary page={page} whole={all?.total ?? 0} shown={rows.length} q={q} setState={setState} failed={!!error} />
          <Table cols={[112, "3fr", "1.8fr", "2.6fr", 94, 88, 78, "2.6fr", 70]}>
            <thead>
              <tr>
                {COLUMNS.map((c) => (
                  <SortHead key={c.by} by={c.by} sort={sort} setSort={setSort} title={c.title}>{c.label}</SortHead>
                ))}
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

// COLUMNS are the list's columns. Every one of them orders the list, and
// title says what it holds and which end comes first.
const COLUMNS = [
  { by: "state", label: "State", title: "How it is doing. Ordered worst first: unhealthy, not ready yet, being deleted, inactive, healthy" },
  { by: "name", label: "Name", title: "Its name. Ordered from a to z" },
  { by: "namespace", label: "Namespace", title: "Its namespace, then its name. What has no namespace comes first" },
  { by: "kind", label: "Kind", title: "Its kind, then the kind's API group. Ordered from a to z" },
  { by: "synced", label: "Synced", title: "Whether what was asked for could be applied. Ordered False, Unknown, True" },
  { by: "ready", label: "Ready", title: "Whether it is ready to use. Ordered False, Unknown, True" },
  { by: "since", label: "Since", title: "How long it has been in the state it is in: when the condition that decides it last changed. Ordered shortest first, which is the most recent" },
  { by: "message", label: "Message", title: "What it reports. Ordered from a to z" },
  { by: "age", label: "Age", title: "Time since it was created. Ordered shortest first, which is the newest" },
];

// SortHead is a column heading, and every heading orders the list. The
// list is always in some order, by namespace and name unless asked
// otherwise, and the heading it is ordered by carries the arrow: selecting
// that one turns the order round, selecting another orders by it. The
// others show where their arrow would be when pointed at.
function SortHead({ by, sort, setSort, title, children }: { by: string; sort: string; setSort: (s: string) => void; title: string; children: React.ReactNode }) {
  const now = sort || "namespace";
  const state = now === by ? "ascending" : now === `-${by}` ? "descending" : "none";
  const next = state === "ascending" ? `-${by}` : by;
  return (
    <th aria-sort={state} className="sortable">
      <button className="sort" onClick={() => setSort(next === "namespace" ? "" : next)} title={`${title}. Select to ${state === "none" ? "order by it" : "turn the order round"}`}>
        <span className="label">{children}</span>
        <span className="arrow" aria-hidden="true">{state === "descending" ? "▼" : "▲"}</span>
      </button>
    </th>
  );
}

// Summary says how what the filter matches is doing, before any row is
// read, and is the one click from everything to what needs attention.
// The three buttons are the last thing in it, against its right edge, and
// everything that comes and goes with the numbers is to their left: a
// button that was just pressed is still under the pointer afterwards.
//
// The total has the room the cluster's own total needs, so the bar beside
// it starts at the same place whether the filter matches 12 or 120,000.
function Summary({ page, whole, shown, q, setState, failed }: { page: Page | null; whole: number; shown: number; q: string; setState: (s: string) => void; failed: boolean }) {
  // A filter that cannot be read has no result to wait for.
  // While loading it is the same strip, so the table under it does not move
  // when the answer arrives.
  if (!page) return failed ? null : <div className="strip"><span className="big">&nbsp;</span><span className="dim">Loading</span></div>;
  const st = page.facets.state ?? {};
  const healthy = st.healthy ?? 0, bad = (st.unhealthy ?? 0) + (st.unknown ?? 0);
  const on = words(q).filter((w) => /^-?state:/.test(w)).sort().join(" ");
  const NR = words(NOT_READY).sort().join(" ");
  return (
    <div className="strip">
      <span className="big" style={{ minWidth: `${Math.max(whole, page.total).toLocaleString().length}ch` }}><Num n={page.total} /></span>
      <span>{page.total === 1 ? "resource" : "resources"}</span>
      {page.total > 0 && !on && <Bar total={healthy + bad} bad={bad} />}
      {page.total > 0 && !on && (
        <span className="dim">
          {bad === 0 ? "none of them has a problem" : <><b className="bad"><Num n={bad} /> not ready</b> · <Num n={healthy} /> healthy</>}
        </span>
      )}
      <span className="dim push">{shown < page.total && <>first {shown.toLocaleString()} shown</>}</span>
      <span className="seg" role="group" aria-label="Which resources to list">
        <button className={on === "" ? "on" : ""} onClick={() => setState("")}>All</button>
        <button className={on === NR ? "on" : ""} onClick={() => setState(NOT_READY)} title="Unhealthy, or not ready yet">Not ready</button>
        <button className={on === "state:healthy" ? "on" : ""} onClick={() => setState("state:healthy")}>Healthy</button>
      </span>
    </div>
  );
}

// The sidebar is how a list of a hundred thousand resources is cut down,
// so it is ordered the way the question is asked: what kind of thing, is
// it well, whose is it, and then Crossplane's own cuts: which provider
// reconciles it, which composition it was made from.
//
// It is a map, and a map does not redraw itself when pointed at. What it
// lists, and in what order, comes from the whole cluster and never from
// the filter: a click changes the counts and nothing else. An option the
// filter leaves empty stays where it was, greyed, so the way back to it is
// where it always was. Beside each count, in red, is how many of those are
// not ready, which is what says where to look.
type Toggle = (key: string, value: string) => void;

const STATES: { id: string; hint: string }[] = [
  { id: "unhealthy", hint: "A condition that decides its health is False" },
  { id: "unknown", hint: "Not ready yet, and nothing says why: still being created, or not reconciled" },
  { id: "deleting", hint: "Has a deletion timestamp" },
  { id: "inactive", hint: "Switched off on purpose: an old package revision, a definition nobody activated" },
  { id: "healthy", hint: "Nothing that decides its health is False" },
];

// byTotal orders values by how many resources the cluster has of each, so
// the order is the same whatever is filtered.
const byTotal = (totals: Record<string, number> = {}) =>
  Object.entries(totals).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([v]) => v);

function Sidebar({ page, all, q, toggle, clear }: { page: Page | null; all: Page | null; q: string; toggle: Toggle; clear: (key: string) => void }) {
  if (!page) return <aside className="facets" />;
  // Until the whole is known, what the filter matches stands in for it.
  const whole = all ?? page;
  const f = page.facets, u = page.unready ?? {};
  const any = (key: string) => words(q).some((w) => new RegExp(`^-?(${key}${key === "ns" ? "|namespace" : ""}):`).test(w));
  // With a state chosen every count is of that state, and "how many of
  // these are not ready" would only repeat it.
  const showBad = !any("state");
  // The two columns of numbers are as wide as the largest number the
  // cluster has for them, whatever the filter leaves: a cluster of 100,000
  // needs more room than one of 900, and needs it on every row alike.
  const widest = (m: Record<string, Record<string, number>> = {}) => Math.max(0, ...Object.values(m).flatMap((v) => Object.values(v))).toLocaleString().length;
  const cols = { "--w-tot": `${Math.max(5, widest(whole.facets), widest(f))}ch`, "--w-bad": `${Math.max(widest(whole.unready), widest(u))}ch` } as React.CSSProperties;
  return (
    <aside className="facets" aria-label="Narrow the list" style={cols}>
      <Categories page={page} whole={whole} q={q} toggle={toggle} active={any("category") || any("kind")} clear={() => clear("category|kind")} showBad={showBad} />
      <Section title="State" active={any("state")} clear={() => clear("state")}>
        <ul>
          {STATES.filter((s) => whole.facets.state?.[s.id] || f.state?.[s.id] || has(q, "state", s.id)).map((s) => {
            const n = f.state?.[s.id] ?? 0;
            return (
              <li key={s.id}>
                <button className={`${has(q, "state", s.id) ? "on" : ""} ${n ? "" : "zero"} state-${s.id}`} onClick={() => toggle("state", s.id)} title={s.hint} aria-pressed={has(q, "state", s.id)}>
                  <i className={`dot ${s.id}`} />
                  <span>{s.id}</span>
                  <Count n={n} />
                </button>
              </li>
            );
          })}
        </ul>
      </Section>
      <Values title="Namespace" hint="Cluster-scoped resources have none" k="ns" totals={whole.facets.namespace} counts={f.namespace} unready={showBad ? u.namespace : undefined} q={q} toggle={toggle} clear={clear} />
      <Values title="Provider" hint="The provider that reconciles a managed resource" k="provider" totals={whole.facets.provider} counts={f.provider} unready={showBad ? u.provider : undefined} q={q} toggle={toggle} clear={clear} closed />
      <Values title="Composition" hint="The composition a composite resource was made from" k="composition" totals={whole.facets.composition} counts={f.composition} unready={showBad ? u.composition : undefined} q={q} toggle={toggle} clear={clear} closed />
      <Values title="Composition revision" hint="The revision of its composition a composite is on" k="revision" totals={whole.facets.revision} counts={f.revision} unready={showBad ? u.revision : undefined} q={q} toggle={toggle} clear={clear} closed />
      <Values title="Provider config" hint="The provider config a managed resource uses" k="config" label={configLabel} totals={whole.facets.providerconfig} counts={f.providerconfig} unready={showBad ? u.providerconfig : undefined} q={q} toggle={toggle} clear={clear} closed />
    </aside>
  );
}

// Section is one way of narrowing the list. It folds only when its reader
// folds it, and says when it is narrowing, with the way back.
function Section({ title, hint, count, active, clear, closed, legend, children }: { title: string; hint?: string; count?: number; active: boolean; clear: () => void; closed?: boolean; legend?: boolean; children: React.ReactNode }) {
  const [open, setOpen] = useState(!closed || active);
  // A section that starts narrowing the list shows what it narrows by.
  useEffect(() => {
    if (active) setOpen(true);
  }, [active]);
  return (
    <section className={active ? "active" : ""}>
      <h3>
        <button className="fold" aria-expanded={open} onClick={() => setOpen(!open)} title={hint}>
          <span className="tw-arrow">{open ? "▾" : "▸"}</span>
          {title}
        </button>
        {active && <button className="quiet" onClick={clear} title={`Stop filtering by ${title.toLowerCase()}`}>clear</button>}
        {!open && count !== undefined && <span className="n"><span>{count}</span></span>}
        {open && legend && !active && <span className="key" aria-hidden="true"><b>not ready</b><span>total</span></span>}
      </h3>
      {open && children}
    </section>
  );
}

// Count is a total and, when some of it is not ready, how many. The two
// keep their own columns down a section.
function Count({ n, bad }: { n: number; bad?: number }) {
  return (
    <span className="n">
      <b title={bad ? `${bad.toLocaleString()} of ${n.toLocaleString()} not ready` : undefined}>{bad ? <Num n={bad} /> : "\u200b"}</b>
      <span><Num n={n} /></span>
    </span>
  );
}

// Values lists the values of one key, in the cluster's order.
// configLabel reads a provider config's identity, Kind.group/name or
// Kind.group/namespace/name, as its name and where it is from. Every
// provider has a "default", so the name alone would merge them. One that
// starts with "?" is referenced by resources and does not exist.
function configLabel(id: string) {
  const parts = id.split("/");
  const name = parts[parts.length - 1];
  if (id.startsWith("?")) {
    return (
      <>
        <span className="mono">{name}</span>
        <span className="grp missing">not found</span>
      </>
    );
  }
  const dot = parts[0].indexOf(".");
  const kind = parts[0].slice(0, dot), grp = parts[0].slice(dot + 1);
  return (
    <>
      <span className="mono">{parts.length === 3 ? `${parts[1]}/${name}` : name}</span>
      <span className="grp">{kind === "ClusterProviderConfig" ? "cluster · " : ""}{grp}</span>
    </>
  );
}

function Values(props: { title: string; hint: string; k: string; label?: (v: string) => React.ReactNode; totals?: Record<string, number>; counts?: Record<string, number>; unready?: Record<string, number>; q: string; toggle: Toggle; clear: (key: string) => void; closed?: boolean }) {
  const [all, setAll] = useState(false);
  const counts = props.counts ?? {};
  const on = (v: string) => has(props.q, props.k, v);
  // The cluster's values, and any the filter names that the cluster has not.
  const values = byTotal({ ...counts, ...props.totals });
  if (values.length === 0) return null;
  // What is chosen is always shown, however far down the list it is.
  const visible = all ? values : [...values.slice(0, FACET_ROWS), ...values.slice(FACET_ROWS).filter(on)];
  const max = Math.max(1, ...values.map((v) => counts[v] ?? 0));
  return (
    <Section title={props.title} hint={props.hint} count={values.length} active={values.some(on)} clear={() => props.clear(props.k)} closed={props.closed}>
      <ul>
        {visible.map((v) => {
          const n = counts[v] ?? 0;
          return (
            <li key={v}>
              <button className={`${on(v) ? "on" : ""} ${n ? "" : "zero"}`} onClick={() => props.toggle(props.k, v)} title={n ? v : `${v}: nothing here matches the rest of the filter`} aria-pressed={on(v)}>
                <i className="fill" style={{ width: `${(n / max) * 100}%` }} />
                {props.label ? <span>{props.label(v)}</span> : <span className="mono">{v}</span>}
                <Count n={n} bad={props.unready?.[v]} />
              </button>
            </li>
          );
        })}
      </ul>
      {values.length > FACET_ROWS && (
        <button className="quiet showall" onClick={() => setAll(!all)}>
          {all ? "Show fewer" : `Show all ${values.length}`}
        </button>
      )}
    </Section>
  );
}

// Categories is Crossplane's own grouping, with the kinds inside each: a
// Bucket is found under managed resources, a ProviderRevision under
// packages. A category and its kinds are one choice at two depths, so
// choosing at one replaces the other, and both always show every option.
function Categories({ page, whole, q, toggle, active, clear, showBad }: { page: Page; whole: Page; q: string; toggle: Toggle; active: boolean; clear: () => void; showBad: boolean }) {
  // Opened and closed by the reader only; null is "not touched yet".
  const [opened, setOpened] = useState<Record<string, boolean>>({});
  const [all, setAll] = useState<Set<string>>(new Set());
  const counts = page.facets.category ?? {}, kindCounts = page.facets.kind ?? {};
  const bad = showBad ? page.unready?.category ?? {} : {}, badKind = showBad ? page.unready?.kind ?? {} : {};
  const kinds = new Map<string, string[]>();
  // A kind arrives as "category/Kind.group": the group is part of what it
  // is, since two providers can each have a Bucket.
  for (const k of byTotal({ ...kindCounts, ...whole.facets.kind })) {
    const slash = k.indexOf("/");
    const cat = k.slice(0, slash);
    kinds.set(cat, [...(kinds.get(cat) ?? []), k.slice(slash + 1)]);
  }
  const bare = (kind: string) => kind.split(".")[0];
  // Chosen by its full name, or by its bare name typed into the filter.
  const chosen = (kind: string) => has(q, "kind", kind) || has(q, "kind", bare(kind));
  const present = CATEGORIES.filter((c) => whole.facets.category?.[c.id] || counts[c.id]);
  if (present.length === 0) return null;
  return (
    <Section title="In Crossplane" hint="What a resource is in Crossplane's model. Filter key: category" active={active} clear={clear} legend={showBad}>
      <ul>
        {present.map((c) => {
          const on = has(q, "category", c.id);
          const mine = kinds.get(c.id) ?? [];
          // Until its arrow is used, a category is open when something in
          // it is chosen. Choosing never closes what the reader opened.
          const open = opened[c.id] ?? (on || mine.some(chosen));
          const visible = all.has(c.id) ? mine : [...mine.slice(0, FACET_ROWS), ...mine.slice(FACET_ROWS).filter(chosen)];
          // The group is shown where the name alone would not tell two kinds apart.
          const names = new Map<string, number>();
          for (const k of mine) names.set(bare(k), (names.get(bare(k)) ?? 0) + 1);
          const n = counts[c.id] ?? 0;
          return (
            <li key={c.id}>
              <div className="cat">
                <button className="twisty" aria-expanded={open} aria-label={`${open ? "Hide" : "Show"} the kinds of ${c.many}`} title={`${mine.length} ${mine.length === 1 ? "kind" : "kinds"}`} onClick={() => setOpened({ ...opened, [c.id]: !open })}>
                  {open ? "▾" : "▸"}
                </button>
                <button className={`${on ? "on" : ""} ${n ? "" : "zero"}`} onClick={() => toggle("category", c.id)} title={c.hint} aria-pressed={on}>
                  <span>{c.many}</span>
                  <Count n={n} bad={bad[c.id]} />
                </button>
              </div>
              {open && (
                <ul className="kinds">
                  {visible.map((k) => {
                    const kn = kindCounts[`${c.id}/${k}`] ?? 0;
                    return (
                      <li key={k}>
                        <button className={`${chosen(k) ? "on" : ""} ${kn ? "" : "zero"}`} onClick={() => toggle("kind", k)} title={k} aria-pressed={chosen(k)}>
                          <span>
                            {bare(k)}
                            {(names.get(bare(k)) ?? 0) > 1 && <span className="grp">{k.slice(bare(k).length + 1)}</span>}
                          </span>
                          <Count n={kn} bad={badKind[`${c.id}/${k}`]} />
                        </button>
                      </li>
                    );
                  })}
                  {mine.length > FACET_ROWS && (
                    <li>
                      <button
                        className="quiet showall"
                        onClick={() => {
                          const next = new Set(all);
                          if (!next.delete(c.id)) next.add(c.id);
                          setAll(next);
                        }}
                      >
                        {all.has(c.id) ? "Show fewer" : `Show all ${mine.length} kinds`}
                      </button>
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
