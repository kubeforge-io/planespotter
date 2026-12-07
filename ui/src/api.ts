export interface Status {
  version: string;
  cluster: string;
  state: "discovering" | "syncing" | "ready";
  objects: number;
  kinds: Record<string, number>;
  kindTotal: number;
}

export interface Row {
  uid: string;
  role: string;
  apiVersion: string;
  kind: string;
  namespace?: string;
  name: string;
  state: "healthy" | "unhealthy" | "unknown" | "deleting";
  ready: string;
  synced: string;
  summary?: string;
  created: number;
  paused?: boolean;
  error?: string;
}

export interface Page {
  query: string;
  total: number;
  rows: Row[];
  facets: Record<string, Record<string, number>>;
  nextCursor?: string;
}

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const resp = await fetch(path, { signal });
  const body = await resp.json().catch(() => ({}));
  if (!resp.ok) throw new Error(body.error ?? `HTTP ${resp.status}`);
  return body as T;
}

export const getStatus = (signal?: AbortSignal) => get<Status>("/api/v1/status", signal);

export function getObjects(q: string, cursor?: string, signal?: AbortSignal) {
  const p = new URLSearchParams({ q, limit: "100" });
  if (cursor) p.set("cursor", cursor);
  return get<Page>(`/api/v1/objects?${p}`, signal);
}

export interface Condition {
  type: string;
  status: string;
  reason?: string;
  message?: string;
  lastTransition?: number;
}

export interface ObjectDetail extends Row {
  conditions: Condition[];
  labels?: Record<string, string>;
  externalName?: string;
  providerConfig?: string;
  composition?: string;
  revision?: string;
  ancestors: Row[];
}

export type NodeState = Row["state"] | "missing" | "untracked";

export interface TreeNode extends Omit<Row, "state"> {
  state: NodeState;
  parent: number;
  missing?: string;
  conditions?: Condition[];
  descendants: number;
  unready: number;
}

export interface Tree {
  nodes: TreeNode[];
  truncated: boolean;
  maxNodes: number;
  warnAbove: number;
}

export const getObject = (uid: string, signal?: AbortSignal) =>
  get<ObjectDetail>(`/api/v1/objects/${encodeURIComponent(uid)}`, signal);
export const getTree = (uid: string, signal?: AbortSignal) =>
  get<Tree>(`/api/v1/objects/${encodeURIComponent(uid)}/tree`, signal);

export interface ErrorCluster {
  id: string;
  message: string;
  count: number;
  kinds: Record<string, number>;
}

export const getErrors = (signal?: AbortSignal) =>
  get<{ clusters: ErrorCluster[]; total: number }>("/api/v1/errors", signal);
