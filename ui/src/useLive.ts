import { useEffect, useState } from "react";
import { useRevision } from "./live";

// useLive loads something and loads it again whenever the cluster changes.
export function useLive<T>(load: (signal: AbortSignal) => Promise<T>, deps: unknown[] = []): { data: T | null; error: string } {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState("");
  const rev = useRevision();
  useEffect(() => {
    const ctl = new AbortController();
    load(ctl.signal)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => e.name !== "AbortError" && setError(e.message));
    return () => ctl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [rev, ...deps]);
  return { data, error };
}
