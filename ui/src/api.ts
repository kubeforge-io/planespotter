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
  category: string;
  apiVersion: string;
  kind: string;
  namespace?: string;
  name: string;
  state: "healthy" | "unhealthy" | "unknown" | "deleting" | "inactive";
  ready: string;
  synced: string;
  summary?: string;
  created: number;
  since?: number;
  paused?: boolean;
  error?: string;
}

export interface Page {
  query: string;
  total: number;
  rows: Row[];
  // facets counts what choosing each value would give; unready, how many
  // of those are not ready.
  facets: Record<string, Record<string, number>>;
  unready: Record<string, Record<string, number>>;
  nextCursor?: string;
}

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const resp = await fetch(path, { signal });
  if (!resp.ok) {
    const body = await resp.json().catch(() => ({}));
    throw new Error(body.error ?? `HTTP ${resp.status}`);
  }
  // A body cut short is a failure, not an empty answer.
  return (await resp.json()) as T;
}

export const getStatus = (signal?: AbortSignal) => get<Status>("/api/v1/status", signal);

// sort is "" for the order of namespaces and names, or one of the list's
// columns (state, name, namespace, kind, synced, ready, since, message,
// age), with a minus before it to turn that column's order round.
export function getObjects(q: string, cursor?: string, signal?: AbortSignal, sort = "") {
  const p = new URLSearchParams({ q, limit: "100" });
  if (cursor) p.set("cursor", cursor);
  if (sort) p.set("sort", sort);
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
  updatePolicy?: string;
  ancestors: Row[];
  related: Relation[];
  links: ListLink[];
  resourceVersion: string;
  package?: string;
  finalizers?: string[];
  generation: number;
  observedGeneration?: number;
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

// Cause is one reason a composite is not ready, with how many of its
// resources share it and the first of them, as an index into the nodes.
export interface Cause {
  kind: "error" | "missing" | "silent" | "pending";
  error?: string;
  message: string;
  count: number;
  first: number;
}

export interface Tree {
  nodes: TreeNode[];
  causes: Cause[] | null;
  truncated: boolean;
  maxNodes: number;
  warnAbove: number;
}

// getFacets counts what matches a query by state, role, kind and namespace.
export const getFacets = (q: string, signal?: AbortSignal) => get<Page>(`/api/v1/objects?${new URLSearchParams({ q, limit: "1" })}`, signal);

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

export interface Relation {
  label: string;
  object?: Row;
  text?: string;
  note?: string;
}

export interface ListLink {
  label: string;
  query: string;
  total: number;
  unready: number;
}

export interface Count {
  total: number;
  unready: number;
}

export interface RawObject {
  yaml: string;
  resourceVersion: string;
  hidden: string[] | null;
  command: string;
}

export interface KubeEvent {
  type: string;
  reason: string;
  message: string;
  count: number;
  last: number;
  source?: string;
}

export interface Package extends Row {
  image: string;
  revision?: string;
  installed: string;
  healthy: string;
  kinds: number;
  managed: Count;
  compositions: number;
}

export interface ApiDef extends Row {
  group: string;
  xrKind: string;
  claimKind?: string;
  scope?: string;
  versions: string[] | null;
  established: string;
  compositions: Row[];
  composites: Count;
  claims: Count;
  installedBy?: string;
}

export interface OverviewLine extends Count {
  label: string;
  query: string;
}

// Unreadable is a kind Planespotter follows but may not read, or cannot.
export interface Unreadable {
  kind: string;
  group: string;
  resource: string;
  namespaced: boolean;
  package?: string;
  forbidden: boolean;
  error?: string;
}

// Missing is something resources point at that does not exist.
export interface Missing {
  what: string;
  name: string;
  detail?: string;
  query?: string;
  count: number;
  unready: number;
  by: string;
  uid?: string;
}

export interface Overview {
  platform: OverviewLine[];
  workload: OverviewLine[];
  errors: ErrorCluster[];
  errorTotal: number;
  unreadable: Unreadable[];
  missing: Missing[] | null;
  // The last day by the hour, the most recent hour last: how many
  // resources became healthy and unhealthy in each.
  changes: { healthy: number[]; unhealthy: number[] };
}

const enc = encodeURIComponent;
export const getYAML = (uid: string, signal?: AbortSignal) => get<RawObject>(`/api/v1/objects/${enc(uid)}/yaml`, signal);
export const getEvents = (uid: string, signal?: AbortSignal) =>
  get<{ events: KubeEvent[]; unavailable?: string }>(`/api/v1/objects/${enc(uid)}/events`, signal);
export interface PipelineStep {
  name: string;
  function: string;
  object?: Row;
  input?: string;
  credentials?: string[];
}
export const getPipeline = (uid: string, signal?: AbortSignal) => get<{ mode: string; steps: PipelineStep[] }>(`/api/v1/objects/${enc(uid)}/pipeline`, signal);
export const getPackages = (signal?: AbortSignal) => get<{ packages: Package[] }>("/api/v1/packages", signal);
export const getApis = (signal?: AbortSignal) => get<{ apis: ApiDef[] }>("/api/v1/apis", signal);
// What one part of the control plane runs; why says what stood in the way
// when that is not known.
export interface Version {
  version?: string;
  why?: string;
}
export const getVersions = (signal?: AbortSignal) => get<{ kubernetes: Version; crossplane: Version }>("/api/v1/versions", signal);
export const getOverview = (signal?: AbortSignal) => get<Overview>("/api/v1/overview", signal);
export const listPath = (q: string) => `/resources?q=${enc(q)}`;

// NOT_READY selects what every count calls "not ready": unhealthy, or not
// ready yet. What is inactive or being deleted is neither.
export const NOT_READY = "state:unhealthy state:unknown";
export const notReady = (q: string) => listPath(`${q} ${NOT_READY}`.trim());

// WORKLOAD selects what Crossplane makes, and leaves out what it is made of:
// packages and their revisions, definitions, compositions, provider configs.
// It is what the overview's total counts, so that total is the sum of the
// figures beside it.
export const WORKLOAD = "category:claim category:composite category:managed category:composed";

// What a filter can offer while it is typed.
export interface FilterKey {
  key: string;
  alias?: string;
  doc: string;
  values?: string[];
}
export interface FilterValue {
  value: string;
  count?: number;
}
export const getFilterKeys = (signal?: AbortSignal) => get<{ keys: FilterKey[] }>("/api/v1/suggest", signal).then((r) => r.keys);
export const getFilterValues = (key: string, part: string, rest: string, signal?: AbortSignal) =>
  get<{ values: FilterValue[] }>(`/api/v1/suggest?${new URLSearchParams({ key, v: part, q: rest })}`, signal).then((r) => r.values);
