import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { FilterKey, FilterValue } from "./api";

// Filter is the one filter box every list uses. What can be filtered on is
// not written in a placeholder: it is offered while typing. A word
// suggests the keys that start with it; a key and a colon suggest the
// values that key has in what is listed, with how many of each.
//
//   nam        ->  name:  namespace:
//   namespace: ->  team-a 412   team-b 96   ...
//
// Tab or a click takes a suggestion, Enter applies the filter.

interface Token {
  start: number;
  end: number;
  not: boolean;
  key: string | null; // null while the key itself is being typed
  text: string; // the key so far, or the value so far
}

// tokenAt finds the word the caret is in.
function tokenAt(s: string, caret: number): Token {
  let start = caret;
  while (start > 0 && !/\s/.test(s[start - 1])) start--;
  let end = caret;
  while (end < s.length && !/\s/.test(s[end])) end++;
  let word = s.slice(start, end);
  const not = word.startsWith("-");
  if (not) word = word.slice(1);
  const colon = word.indexOf(":");
  if (colon < 0) return { start, end, not, key: null, text: word };
  return { start, end, not, key: word.slice(0, colon), text: word.slice(colon + 1) };
}

interface Item {
  insert: string; // what the word becomes
  label: ReactNode;
  hint?: ReactNode;
  done: boolean; // a value completes the word; a key does not
}

export function Filter(props: {
  value: string;
  onApply: (q: string) => void;
  keys: FilterKey[];
  // values returns what a key can be, given what has been typed of the
  // value and the rest of the filter.
  values: (key: string, part: string, rest: string, signal: AbortSignal) => Promise<FilterValue[]>;
  noun: string;
  autoFocus?: boolean;
}) {
  const { keys } = props;
  const input = useRef<HTMLInputElement>(null);
  const [draft, setDraft] = useState(props.value);
  const [caret, setCaret] = useState(props.value.length);
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState(-1);
  const [fetched, setFetched] = useState<{ for: string; values: FilterValue[] }>({ for: "", values: [] });
  useEffect(() => setDraft(props.value), [props.value]);

  // "/" reaches the filter from anywhere on the page, as in most consoles.
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (e.key !== "/" || t.tagName === "INPUT" || t.tagName === "TEXTAREA") return;
      e.preventDefault();
      input.current?.focus();
    };
    addEventListener("keydown", on);
    return () => removeEventListener("keydown", on);
  }, []);

  const tok = useMemo(() => tokenAt(draft, Math.min(caret, draft.length)), [draft, caret]);
  const doc = tok.key === null ? undefined : keys.find((k) => k.key === tok.key || k.alias === tok.key);
  const rest = (draft.slice(0, tok.start) + draft.slice(tok.end)).trim();

  // Values of a key with a fixed set are known; the others are asked for.
  const want = open && doc && !doc.values ? `${doc.key}\n${tok.text}\n${rest}` : "";
  useEffect(() => {
    if (!want || !doc) return;
    const ctl = new AbortController();
    const id = setTimeout(() => {
      props
        .values(doc.key, tok.text, rest, ctl.signal)
        .then((values) => setFetched({ for: want, values }))
        .catch(() => {});
    }, 90);
    return () => {
      clearTimeout(id);
      ctl.abort();
    };
  }, [want]);

  const items: Item[] = useMemo(() => {
    const sign = tok.not ? "-" : "";
    if (tok.key === null) {
      const t = tok.text.toLowerCase();
      const hit = (k: FilterKey) => (k.key.startsWith(t) ? 0 : k.alias?.startsWith(t) ? 1 : k.key.includes(t) ? 2 : -1);
      return keys
        .map((k) => ({ k, rank: hit(k) }))
        .filter((x) => x.rank >= 0)
        .sort((a, b) => a.rank - b.rank)
        .map(({ k }) => ({
          insert: `${sign}${k.key}:`,
          done: false,
          label: <><b>{k.key}:</b>{k.alias && <span className="alias"> or {k.alias}:</span>}</>,
          hint: k.doc,
        }));
    }
    if (!doc) return [];
    const quote = (v: string) => (/\s/.test(v) ? JSON.stringify(v) : v);
    const t = tok.text.toLowerCase();
    const values: FilterValue[] = doc.values
      ? doc.values.filter((v) => v.includes(t)).map((value) => ({ value }))
      : fetched.for === want ? fetched.values : [];
    return values
      .filter((v) => v.value !== tok.text || values.length > 1)
      .map((v) => ({
        insert: `${sign}${tok.key}:${quote(v.value)}`,
        done: true,
        label: <span className="mono">{v.value}</span>,
        hint: v.count === undefined ? undefined : v.count.toLocaleString(),
      }));
  }, [tok, keys, doc, fetched, want]);
  useEffect(() => setAt(-1), [tok.key, tok.text]);

  const apply = useCallback((q: string) => {
    setOpen(false);
    props.onApply(q.trim().replace(/\s+/g, " "));
  }, [props.onApply]);

  // take puts a suggestion in place of the word being typed. A value
  // finishes the word and applies the filter; a key waits for its value.
  const take = (it: Item) => {
    const before = draft.slice(0, tok.start), after = draft.slice(tok.end);
    const next = before + it.insert + (it.done && !after.startsWith(" ") ? " " : "") + after;
    const pos = before.length + it.insert.length + (it.done ? 1 : 0);
    setDraft(next);
    setCaret(pos);
    requestAnimationFrame(() => input.current?.setSelectionRange(pos, pos));
    if (it.done) apply(next);
    else setOpen(true);
  };

  const unknown = tok.key !== null && tok.key !== "" && !doc;
  const show = open && (items.length > 0 || unknown);
  return (
    <form
      className="search"
      role="search"
      onSubmit={(e) => {
        e.preventDefault();
        apply(draft);
      }}
    >
      <div className="filter">
        <input
          ref={input}
          value={draft}
          onChange={(e) => {
            setDraft(e.target.value);
            setCaret(e.target.selectionStart ?? e.target.value.length);
            setOpen(true);
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart ?? 0)}
          onClick={() => setOpen(true)}
          onBlur={() => setOpen(false)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              if (show) setOpen(false);
              else input.current?.blur();
            } else if (e.key === "ArrowDown" && items.length) {
              e.preventDefault();
              setOpen(true);
              setAt((at + 1) % items.length);
            } else if (e.key === "ArrowUp" && items.length) {
              e.preventDefault();
              setAt(at <= 0 ? items.length - 1 : at - 1);
            } else if (show && items.length && (e.key === "Tab" || (e.key === "Enter" && at >= 0))) {
              e.preventDefault();
              take(items[Math.max(at, 0)]);
            }
          }}
          placeholder={`Filter ${props.noun}: type a word, or press ↓ to see what you can filter on`}
          spellCheck={false}
          autoComplete="off"
          autoFocus={props.autoFocus}
          aria-label={`Filter ${props.noun}`}
          aria-autocomplete="list"
          aria-expanded={show}
        />
        <kbd title="Press / to reach the filter">/</kbd>
        {show && (
          // Taking a suggestion must not take the focus from the input.
          <ul className="suggest" role="listbox" onMouseDown={(e) => e.preventDefault()}>
            {tok.key === null && tok.text !== "" && (
              <li className="note">
                Enter looks for <b className="mono">{tok.text}</b> in names. Or filter on:
              </li>
            )}
            {unknown && <li className="note">There is no filter called <b className="mono">{tok.key}</b>.</li>}
            {items.map((it, i) => (
              <li key={it.insert} role="option" aria-selected={i === at} className={i === at ? "on" : ""} onMouseEnter={() => setAt(i)} onClick={() => take(it)}>
                <span>{it.label}</span>
                {it.hint !== undefined && <span className="hint">{it.hint}</span>}
              </li>
            ))}
            <li className="keys">
              <kbd>Tab</kbd> take <kbd>↑</kbd><kbd>↓</kbd> choose <kbd>Enter</kbd> apply <span>a leading <kbd>-</kbd> excludes</span>
            </li>
          </ul>
        )}
      </div>
      {props.value && (
        <button type="button" className="quiet" onClick={() => apply("")}>
          Clear
        </button>
      )}
    </form>
  );
}

// ---- lists that are whole in the page ----

// Field is one thing a row of a small list can be filtered on.
export interface Field<T> {
  key: string;
  alias?: string;
  doc: string;
  get: (row: T) => string | string[] | undefined;
}

const list = (v: string | string[] | undefined) => (v === undefined ? [] : Array.isArray(v) ? v : [v]);

// matchRows filters rows the way the server filters resources: words are
// ANDed, key:value compares one field, a bare word looks in all of them,
// and a leading "-" excludes.
export function matchRows<T>(rows: T[], fields: Field<T>[], q: string): T[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return rows;
  return rows.filter((row) =>
    words.every((w) => {
      const not = w.startsWith("-") && w.length > 1;
      if (not) w = w.slice(1);
      const colon = w.indexOf(":");
      const f = colon > 0 ? fields.find((x) => x.key === w.slice(0, colon) || x.alias === w.slice(0, colon)) : undefined;
      const want = f ? w.slice(colon + 1) : w;
      const hay = (f ? [f] : fields).flatMap((x) => list(x.get(row))).map((v) => v.toLowerCase());
      const hit = f ? hay.some((v) => v === want) || (want !== "" && hay.some((v) => v.includes(want))) : hay.some((v) => v.includes(want));
      return hit !== not;
    }),
  );
}

// useRowFilter gives a small list the same filter box, with its values
// counted from the rows themselves. The filter lives in the address.
export function useRowFilter<T>(rows: T[], fields: Field<T>[], noun: string): { shown: T[]; q: string; box: ReactNode } {
  const read = () => new URLSearchParams(location.search).get("q") ?? "";
  const [q, setQ] = useState(read);
  useEffect(() => {
    const on = () => setQ(read());
    addEventListener("popstate", on);
    return () => removeEventListener("popstate", on);
  }, []);
  const apply = useCallback((next: string) => {
    const url = new URL(location.href);
    if (next) url.searchParams.set("q", next);
    else url.searchParams.delete("q");
    history.replaceState(null, "", url);
    setQ(next);
  }, []);
  const keys = useMemo(() => fields.map(({ key, alias, doc }) => ({ key, alias, doc })), [fields]);
  const values = useCallback(
    async (key: string, part: string, rest: string) => {
      const f = fields.find((x) => x.key === key);
      if (!f) return [];
      const counts = new Map<string, number>();
      for (const row of matchRows(rows, fields, rest)) for (const v of list(f.get(row))) if (v) counts.set(v, (counts.get(v) ?? 0) + 1);
      const p = part.toLowerCase();
      return [...counts]
        .filter(([v]) => v.toLowerCase().includes(p))
        .sort((a, b) => Number(b[0].toLowerCase().startsWith(p)) - Number(a[0].toLowerCase().startsWith(p)) || b[1] - a[1] || a[0].localeCompare(b[0]))
        .slice(0, 12)
        .map(([value, count]) => ({ value, count }));
    },
    [rows, fields],
  );
  const shown = useMemo(() => matchRows(rows, fields, q), [rows, fields, q]);
  return { shown, q, box: <Filter value={q} onApply={apply} keys={keys} values={values} noun={noun} /> };
}
