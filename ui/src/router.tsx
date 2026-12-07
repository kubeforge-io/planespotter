import { useEffect, useState, type CSSProperties, type ReactNode } from "react";

// A router small enough to read: paths are /, and /o/<uid>.
const listeners = new Set<() => void>();

export function navigate(to: string) {
  history.pushState(null, "", to);
  listeners.forEach((l) => l());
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
