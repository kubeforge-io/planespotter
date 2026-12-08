import { useEffect, useState } from "react";

// One connection per tab tells every view when the index has changed. A view
// refetches what it shows; the stream itself carries no data.
let source: EventSource | null = null;
let revision = 0;
const listeners = new Set<(rev: number) => void>();

function connect() {
  source = new EventSource("/api/v1/stream");
  source.onmessage = (e) => {
    revision = Number(e.data);
    listeners.forEach((l) => l(revision));
  };
  // EventSource reconnects by itself; the first message after it does
  // carries the current revision, so nothing is missed.
}

export function useRevision(): number {
  const [rev, setRev] = useState(revision);
  useEffect(() => {
    if (!source) connect();
    listeners.add(setRev);
    return () => {
      listeners.delete(setRev);
    };
  }, []);
  return rev;
}
