import { useEffect, useState, type CSSProperties, type ReactNode } from "react";

// A router small enough to read: paths are /, and /o/<uid>.
const listeners = new Set<() => void>();

// arrivedBy says how the page on screen was reached: by going back or
// forward in history, or by following a link. A list restores where its
// reader was only for the first.
export let arrivedBy: "history" | "link" = "link";
// Pages are drawn after the address changes, so the browser cannot put the
// scroll position back itself; the pages that keep one do.
history.scrollRestoration = "manual";
// leftAt is how far down the page was when a link was followed, before the
// new page was put at its top; -1 when the page was left through history.
export let leftAt = -1;
addEventListener("popstate", () => {
  arrivedBy = "history";
  leftAt = -1;
});

export function navigate(to: string) {
  arrivedBy = "link";
  leftAt = scrollY;
  history.pushState(null, "", to);
  listeners.forEach((l) => l());
  // A new page starts at its top, as it would after a full load.
  if (!to.includes("#")) scrollTo(0, 0);
}

export function usePath(): string {
  const [path, setPath] = useState(location.pathname);
  useEffect(() => {
    const on = () => setPath(location.pathname);
    listeners.add(on);
    addEventListener("popstate", on);
    return () => {
      listeners.delete(on);
      removeEventListener("popstate", on);
    };
  }, []);
  return path;
}

export function Link({ to, children, className, title, style }: { to: string; children: ReactNode; className?: string; title?: string; style?: CSSProperties }) {
  return (
    <a
      href={to}
      className={className}
      title={title}
      style={style}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        navigate(to);
      }}
    >
      {children}
    </a>
  );
}
