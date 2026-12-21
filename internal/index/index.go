// Package index holds every projection in memory and answers lists from it.
// It is rebuilt from the API server on every start; nothing here is durable.
package index

import (
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/btree"

	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// KindState is where a kind is in its lifecycle.
type KindState string

const (
	KindPending   KindState = "pending"   // discovered, sync not started
	KindSyncing   KindState = "syncing"   // first sync in progress
	KindSynced    KindState = "synced"    // watching
	KindForbidden KindState = "forbidden" // the API server refused: unobservable (RBAC)
	KindFailed    KindState = "failed"    // erroring; will be retried
)

// Kind is one entry in the kind catalog.
type Kind struct {
	ID         string `json:"id"` // group/resource
	Group      string `json:"group"`
	Version    string `json:"version"`
	Kind       string `json:"kind"`
	Resource   string `json:"resource"`
	Namespaced bool   `json:"namespaced"`
	Role       string `json:"role"`
	// Package is the provider, function or configuration that installed
	// the kind, when its definition says so.
	Package string    `json:"package,omitempty"`
	State   KindState `json:"state"`
	Error   string    `json:"error,omitempty"`
	Objects int       `json:"objects"`
}

type kindEntry struct {
	Kind
	objs  map[string]*semantics.Obj // by UID
	epoch int                       // bumped at each full sync
	seen  map[string]int            // UID -> epoch it was last listed in
	// listed is set once a full sync has completed: from then on the index
	// holds this kind, however stale, and a later sync only refreshes it.
	listed bool
}

// Index is safe for concurrent use.
type Index struct {
	mu    sync.RWMutex
	kinds map[string]*kindEntry
	byUID map[string]*semantics.Obj
	byKey map[objKey]*semantics.Obj
	// parents maps what a composite or claim references to the UID of the
	// object referencing it.
	parents map[objKey]string

	// slots gives every object a small number, so sets of objects are
	// bitsets. fields holds, per filter key and value, the objects with it,
	// for as long as there are any.
	slots   []*semantics.Obj
	free    []uint32
	live    bitset
	fields  map[string]map[string]*valueSet
	errors  map[string]*errorCluster
	rev     atomic.Uint64
	ordered *btree.BTreeG[*semantics.Obj]
	started time.Time
	// discovered is set once the first pass over CRDs is complete. Before
	// that the kind catalog is known to be partial.
	discovered bool
	// configKinds are the kinds of provider config the cluster has, which
	// is what tells a managed resource's config from another provider's of
	// the same name.
	configKinds []configKind
}

type configKind struct {
	id, group, kind string
	namespaced      bool
}

func isConfigKind(k Kind) bool {
	return k.Role == semantics.RoleProvider && strings.HasSuffix(k.Kind, "ProviderConfig")
}

// configOf names the provider config an object uses or is, as
// Kind.group/name, with the namespace before the name for a namespaced
// config. A provider's configs live in its base group: a Bucket in
// s3.aws.upbound.io uses a config in aws.upbound.io, and the reference says
// which kind. Where the cluster has no such kind of config the name starts
// with "?": the reference points at nothing. Callers hold mu.
func (ix *Index) configOf(o *semantics.Obj) string {
	g := semantics.Group(o.APIVersion)
	if o.Role == semantics.RoleProvider && strings.HasSuffix(o.Kind, "ProviderConfig") {
		if o.Namespace != "" {
			return o.Kind + "." + g + "/" + o.Namespace + "/" + o.Name
		}
		return o.Kind + "." + g + "/" + o.Name
	}
	if o.ProviderConfig == "" {
		return ""
	}
	kind := o.ProviderConfigKind
	if kind == "" {
		// What the API server fills in: a cluster-scoped resource uses a
		// ProviderConfig, a namespaced one a ClusterProviderConfig.
		kind = "ProviderConfig"
		if o.Namespace != "" {
			kind = "ClusterProviderConfig"
		}
	}
	var best *configKind
	for i := range ix.configKinds {
		c := &ix.configKinds[i]
		if c.kind != kind || !(g == c.group || strings.HasSuffix(g, "."+c.group)) {
			continue
		}
		if best == nil || len(c.group) > len(best.group) {
			best = c
		}
	}
	switch {
	case best == nil:
		return "?" + kind + "/" + o.ProviderConfig
	case best.namespaced:
		return kind + "." + best.group + "/" + o.Namespace + "/" + o.ProviderConfig
	}
	return kind + "." + best.group + "/" + o.ProviderConfig
}

// setConfigKind records a kind of provider config, and names again the
// config of every resource that may have been waiting for it: kinds are
// discovered while resources are already being read. Callers hold mu for
// writing.
func (ix *Index) setConfigKind(k Kind) {
	for i, c := range ix.configKinds {
		if c.id == k.ID {
			if c.group == k.Group && c.kind == k.Kind && c.namespaced == k.Namespaced {
				return
			}
			ix.configKinds = append(ix.configKinds[:i], ix.configKinds[i+1:]...)
			break
		}
	}
	ix.configKinds = append(ix.configKinds, configKind{k.ID, k.Group, k.Kind, k.Namespaced})
	for _, e := range ix.kinds {
		if e.Role != semantics.RoleManaged {
			continue
		}
		for uid, o := range e.objs {
			c := ix.configOf(o)
			if c == o.Config {
				continue
			}
			// What is indexed is never written to: a request that got it
			// from Get or from a page of a list reads it without the lock.
			// A copy with the new name takes its place.
			renamed := *o
			renamed.Config = c
			ix.unlink(o)
			e.objs[uid] = &renamed
			ix.link(&renamed)
		}
	}
}

func New() *Index {
	return &Index{
		kinds:   map[string]*kindEntry{},
		byUID:   map[string]*semantics.Obj{},
		byKey:   map[objKey]*semantics.Obj{},
		parents: map[objKey]string{},
		fields:  map[string]map[string]*valueSet{},
		errors:  map[string]*errorCluster{},
		ordered: btree.NewG(32, less),
		started: time.Now(),
	}
}

// less orders objects by namespace, name, kind and UID. It is the list order
// and the cursor order, and it is total, so pages are stable.
func less(a, b *semantics.Obj) bool {
	if a.Namespace != b.Namespace {
		return a.Namespace < b.Namespace
	}
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	return a.UID < b.UID
}

// SetKind adds a kind to the catalog, or updates its description.
func (ix *Index) SetKind(k Kind) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	if isConfigKind(k) {
		defer ix.setConfigKind(k)
	}
	if e, ok := ix.kinds[k.ID]; ok {
		k.State, k.Error, k.Objects = e.State, e.Error, e.Objects
		e.Kind = k
		return
	}
	k.State = KindPending
	ix.kinds[k.ID] = &kindEntry{Kind: k, objs: map[string]*semantics.Obj{}, seen: map[string]int{}}
}

// SetKindState records progress or failure for a kind.
func (ix *Index) SetKindState(id string, s KindState, errText string) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	if e, ok := ix.kinds[id]; ok {
		e.State, e.Error = s, errText
	}
}

// DropKind removes a kind and every object of it.
func (ix *Index) DropKind(id string) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	e, ok := ix.kinds[id]
	if !ok {
		return
	}
	for _, o := range e.objs {
		ix.unlink(o)
	}
	delete(ix.kinds, id)
}

// SetDiscovered marks the kind catalog as complete.
func (ix *Index) SetDiscovered() {
	ix.mu.Lock()
	ix.discovered = true
	ix.rev.Add(1)
	ix.mu.Unlock()
}

// BeginSync starts a full sync of a kind. Objects the sync does not list
// are removed by EndSync.
func (ix *Index) BeginSync(id string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if e, ok := ix.kinds[id]; ok {
		e.epoch++
		// Only a first sync is "syncing". Listing a kind again, after a
		// watch expired or failed, must not make the whole index look
		// unready: what it holds of the kind is still served meanwhile.
		if !e.listed {
			e.State, e.Error = KindSyncing, ""
		}
	}
}

// EndSync completes a full sync: anything not seen since BeginSync was
// deleted while Planespotter was not watching, and goes.
func (ix *Index) EndSync(id string) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	e, ok := ix.kinds[id]
	if !ok {
		return
	}
	for uid, epoch := range e.seen {
		if epoch != e.epoch {
			ix.remove(e, uid)
		}
	}
	e.State, e.Error, e.listed = KindSynced, "", true
}

// Put adds or replaces an object.
func (ix *Index) Put(id string, o *semantics.Obj) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	e, ok := ix.kinds[id]
	if !ok {
		return
	}
	if old, ok := e.objs[o.UID]; ok {
		ix.unlink(old)
	}
	o.Config = ix.configOf(o)
	e.objs[o.UID] = o
	e.seen[o.UID] = e.epoch
	e.Objects = len(e.objs)
	ix.link(o)
}

// Delete removes an object.
func (ix *Index) Delete(id, uid string) {
	ix.mu.Lock()
	ix.rev.Add(1)
	defer ix.mu.Unlock()
	if e, ok := ix.kinds[id]; ok {
		ix.remove(e, uid)
	}
}

func (ix *Index) remove(e *kindEntry, uid string) {
	if o, ok := e.objs[uid]; ok {
		ix.unlink(o)
		delete(e.objs, uid)
	}
	delete(e.seen, uid)
	e.Objects = len(e.objs)
}

// Get returns one object by UID.
func (ix *Index) Get(uid string) (*semantics.Obj, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	o, ok := ix.byUID[uid]
	return o, ok
}

// Each calls f for every object there is at the time of the call. The lock
// is held only to collect them: what is indexed is never written to, so f
// reads the objects without it, and may take as long as it needs.
func (ix *Index) Each(f func(*semantics.Obj)) {
	ix.mu.RLock()
	objs := make([]*semantics.Obj, 0, len(ix.byUID))
	for _, o := range ix.byUID {
		objs = append(objs, o)
	}
	ix.mu.RUnlock()
	for _, o := range objs {
		f(o)
	}
}

// Status summarizes how complete the index is.
type Status struct {
	// State is "discovering" until the kind catalog is complete, "syncing"
	// until every readable kind has been listed once, then "ready".
	State     string         `json:"state"`
	Objects   int            `json:"objects"`
	Kinds     map[string]int `json:"kinds"` // count per KindState
	KindTotal int            `json:"kindTotal"`
	UptimeSec int64          `json:"uptimeSeconds"`
}

func (ix *Index) Status() Status {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	s := Status{Objects: len(ix.byUID), Kinds: map[string]int{}, KindTotal: len(ix.kinds), UptimeSec: int64(time.Since(ix.started).Seconds())}
	for _, e := range ix.kinds {
		s.Kinds[string(e.State)]++
	}
	switch {
	case !ix.discovered:
		s.State = "discovering"
	case s.Kinds[string(KindPending)]+s.Kinds[string(KindSyncing)] > 0:
		s.State = "syncing"
	default:
		s.State = "ready"
	}
	return s
}

// Kinds returns the catalog, sorted by group and kind.
func (ix *Index) Kinds() []Kind {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]Kind, 0, len(ix.kinds))
	for _, e := range ix.kinds {
		out = append(out, e.Kind)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}
