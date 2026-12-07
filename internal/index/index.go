// Package index holds every projection in memory and answers lists from it.
// It is rebuilt from the API server on every start; nothing here is durable.
package index

import (
	"sort"
	"sync"
	"time"

	"github.com/google/btree"

	"github.com/kubeforge-io/planespotter/internal/query"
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
	ID         string    `json:"id"` // group/resource
	Group      string    `json:"group"`
	Version    string    `json:"version"`
	Kind       string    `json:"kind"`
	Resource   string    `json:"resource"`
	Namespaced bool      `json:"namespaced"`
	Role       string    `json:"role"`
	State      KindState `json:"state"`
	Error      string    `json:"error,omitempty"`
	Objects    int       `json:"objects"`
}

type kindEntry struct {
	Kind
	objs  map[string]*semantics.Obj // by UID
	epoch int                       // bumped at each full sync
	seen  map[string]int            // UID -> epoch it was last listed in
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
	ordered *btree.BTreeG[*semantics.Obj]
	started time.Time
	// discovered is set once the first pass over CRDs is complete. Before
	// that the kind catalog is known to be partial.
	discovered bool
}

func New() *Index {
	return &Index{
		kinds:   map[string]*kindEntry{},
		byUID:   map[string]*semantics.Obj{},
		byKey:   map[objKey]*semantics.Obj{},
		parents: map[objKey]string{},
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
	defer ix.mu.Unlock()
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
	defer ix.mu.Unlock()
	if e, ok := ix.kinds[id]; ok {
		e.State, e.Error = s, errText
	}
}

// DropKind removes a kind and every object of it.
func (ix *Index) DropKind(id string) {
	ix.mu.Lock()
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
	ix.mu.Unlock()
}

// BeginSync starts a full sync of a kind. Objects the sync does not list
// are removed by EndSync.
func (ix *Index) BeginSync(id string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if e, ok := ix.kinds[id]; ok {
		e.epoch++
		if e.State != KindSynced {
			e.State, e.Error = KindSyncing, ""
		}
	}
}

// EndSync completes a full sync: anything not seen since BeginSync was
// deleted while Planespotter was not watching, and goes.
func (ix *Index) EndSync(id string) {
	ix.mu.Lock()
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
	e.State, e.Error = KindSynced, ""
}

// Put adds or replaces an object.
func (ix *Index) Put(id string, o *semantics.Obj) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.kinds[id]
	if !ok {
		return
	}
	if old, ok := e.objs[o.UID]; ok {
		ix.unlink(old)
	}
	e.objs[o.UID] = o
	e.seen[o.UID] = e.epoch
	e.Objects = len(e.objs)
	ix.link(o)
}

// Delete removes an object.
func (ix *Index) Delete(id, uid string) {
	ix.mu.Lock()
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

// Cursor is a position in list order: the key of the last row of a page.
type Cursor struct {
	Namespace, Name, Kind, UID string
}

// Result is one page of a list, with counts over the whole result set.
type Result struct {
	Total  int
	Rows   []*semantics.Obj
	Facets map[string]map[string]int
	// Next is set when more rows follow.
	Next *Cursor
}

// FacetFields are the fields counted for every list.
var FacetFields = []string{"state", "role", "kind", "namespace"}

// Query returns the page of up to limit matching objects after the cursor,
// with the total and facet counts for the whole result set.
//
// It is one ordered pass over the index under a read lock. That is linear in
// the number of objects, a few milliseconds per hundred thousand, and is the
// part bitmap indexes replace when lists need to be faster than that.
func (ix *Index) Query(q query.Query, after *Cursor, limit int) Result {
	m := q.Compile()
	res := Result{Facets: map[string]map[string]int{}}
	for _, f := range FacetFields {
		res.Facets[f] = map[string]int{}
	}
	var pivot *semantics.Obj
	if after != nil {
		pivot = &semantics.Obj{Namespace: after.Namespace, Name: after.Name, Kind: after.Kind, UID: after.UID}
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	ix.ordered.Ascend(func(o *semantics.Obj) bool {
		if !m.Match(o) {
			return true
		}
		res.Total++
		res.Facets["state"][o.State.String()]++
		res.Facets["role"][o.Role]++
		res.Facets["kind"][o.Kind]++
		res.Facets["namespace"][o.Namespace]++
		if pivot != nil && !less(pivot, o) {
			return true
		}
		if len(res.Rows) < limit {
			res.Rows = append(res.Rows, o)
		} else if res.Next == nil {
			last := res.Rows[len(res.Rows)-1]
			res.Next = &Cursor{last.Namespace, last.Name, last.Kind, last.UID}
		}
		return true
	})
	return res
}
