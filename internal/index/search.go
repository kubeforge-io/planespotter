package index

import (
	"sort"
	"strings"
	"time"

	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// indexedKeys are the filter keys answered from bitsets. Every object has
// one value for each.
var indexedKeys = []string{"state", "role", "category", "kind", query.KindInGroup, "ns", "group", "ready", "synced", "error", "composition", "revision", "providerconfig", "config", "provider"}

// sparse is the result size up to which rows are sorted rather than read
// from the ordered index.
const sparse = 4096

// facetKind is a field of its own: filters compare kinds without case, the
// facet shows them as written.
const facetKind = "Kind"

// facetCatKind counts kinds under their category, as "category/Kind.group",
// so a list can show Crossplane's own grouping with the kinds inside each.
// The group is part of it: providers reuse names such as Bucket, Cluster and
// Role across groups, and those are different kinds.
const facetCatKind = "CategoryKind"

// facetField maps a facet's name in the API to the field it counts.
var facetField = map[string]string{"state": "state", "category": "category", "kind": facetCatKind, "namespace": "ns",
	"provider": "provider", "providerconfig": "config", "composition": "composition", "revision": "revision"}

// facetKeys are the filter keys a facet leaves out when it counts: its
// own, so that its other values stay on offer. Category and kind are one
// hierarchy, a kind being a narrower choice of the same thing, so each
// leaves out both: with one kind chosen, every category is still there.
var facetKeys = map[string][]string{"state": {"state"}, "category": {"category", "kind", query.KindInGroup}, "kind": {"category", "kind", query.KindInGroup},
	"namespace": {"ns"}, "provider": {"provider"}, "providerconfig": {"providerconfig", "config"}, "composition": {"composition"}, "revision": {"revision"}}

// valueSet is the objects that have one value of a field, and how many they
// are. The count is what says a value is no longer in use: its set is then
// dropped, so values that come and go (the name of a failure, a composition
// revision, a namespace) do not pile up for as long as the process runs, each
// with a bitset the length of the index that every facet count walks.
type valueSet struct {
	bits bitset
	n    int
}

// enter and leave keep the slot table, the bitsets and the error clusters in
// step with one object. Callers hold mu for writing.
func (ix *Index) enter(o *semantics.Obj) {
	if n := len(ix.free); n > 0 {
		o.Slot, ix.free = ix.free[n-1], ix.free[:n-1]
		ix.slots[o.Slot] = o
	} else {
		o.Slot = uint32(len(ix.slots))
		ix.slots = append(ix.slots, o)
	}
	ix.live.set(o.Slot)
	ix.eachValue(o, func(field, value string) {
		m := ix.fields[field]
		if m == nil {
			m = map[string]*valueSet{}
			ix.fields[field] = m
		}
		b := m[value]
		if b == nil {
			b = &valueSet{}
			m[value] = b
		}
		b.bits.set(o.Slot)
		b.n++
	})
	if o.ErrorID != "" {
		c := ix.errors[o.ErrorID]
		if c == nil {
			c = &errorCluster{text: o.ErrorText, kinds: map[string]int{}}
			ix.errors[o.ErrorID] = c
		}
		c.count++
		c.kinds[o.Kind]++
	}
}

func (ix *Index) leave(o *semantics.Obj) {
	ix.live.clear(o.Slot)
	ix.eachValue(o, func(field, value string) {
		if b := ix.fields[field][value]; b != nil {
			b.bits.clear(o.Slot)
			if b.n--; b.n <= 0 {
				delete(ix.fields[field], value)
			}
		}
	})
	ix.slots[o.Slot] = nil
	ix.free = append(ix.free, o.Slot)
	if c := ix.errors[o.ErrorID]; c != nil {
		c.count--
		if c.kinds[o.Kind]--; c.kinds[o.Kind] == 0 {
			delete(c.kinds, o.Kind)
		}
		if c.count == 0 {
			delete(ix.errors, o.ErrorID)
		}
	}
}

func (ix *Index) eachValue(o *semantics.Obj, f func(field, value string)) {
	for _, k := range indexedKeys {
		v, _ := query.Indexed(o, k)
		f(k, v)
	}
	f(facetKind, o.Kind)
	f(facetCatKind, semantics.Category(o)+"/"+query.KindWithGroup(o))
}

// Cursor is a position in list order: the key of the last row of a page.
type Cursor struct {
	Namespace, Name, Kind, UID string
	// N, S and None are the row's value in the column the list is ordered
	// by, when that is not the order of names.
	N    int64  `json:",omitempty"`
	S    string `json:",omitempty"`
	None bool   `json:",omitempty"`
}

// Order is the order rows come in. The zero value is by namespace and
// name, which is the order the index keeps.
type Order struct {
	// By is one of Columns.
	By string
	// Desc turns the column's order round.
	Desc bool
}

// Columns are what a list can be ordered by: the columns it shows.
var Columns = []string{"state", "name", "namespace", "kind", "synced", "ready", "since", "message", "age"}

// sortKey is a row's value in one column, made comparable: a number, or
// text, or nothing at all.
type sortKey struct {
	n    int64
	s    string
	none bool
}

// stateRank puts the states worst first, as the sidebar lists them.
var stateRank = map[semantics.State]int64{semantics.Unhealthy: 0, semantics.Unknown: 1, semantics.Deleting: 2, semantics.Inactive: 3, semantics.Healthy: 4}

// cond ranks a condition False, Unknown, True: what needs looking at first.
func cond(c *semantics.Cond) sortKey {
	switch {
	case c == nil:
		return sortKey{none: true}
	case c.Status == 0:
		return sortKey{n: 0}
	case c.Status > 0:
		return sortKey{n: 2}
	}
	return sortKey{n: 1}
}

// key is the row's value in the column. Ascending is how the column reads
// from small to large as it is shown: names from a to z, the worst state
// first, and for a time the shortest, which is the most recent.
func (or Order) key(o *semantics.Obj) sortKey {
	ago := func(t int64) sortKey { return sortKey{n: -t, none: t == 0} }
	switch or.By {
	case "state":
		return sortKey{n: stateRank[o.State]}
	case "name":
		return sortKey{s: o.Name}
	case "namespace":
		return sortKey{s: o.Namespace}
	case "kind":
		return sortKey{s: o.Kind + "." + semantics.Group(o.APIVersion)}
	case "synced":
		return cond(o.Cond("Synced"))
	case "ready":
		return cond(o.Cond("Ready"))
	case "message":
		return sortKey{s: o.Summary, none: o.Summary == ""}
	case "age":
		return ago(o.Created)
	}
	return ago(o.Since)
}

// before orders two rows by their keys. A row with nothing in the column
// comes after every row that has something, in either direction, and rows
// that are the same there are in name order, so the order is total and
// pages are stable.
func (or Order) before(ka sortKey, a *semantics.Obj, kb sortKey, b *semantics.Obj) bool {
	switch {
	case ka.none != kb.none:
		return kb.none
	case ka.none, ka.n == kb.n && ka.s == kb.s:
		return less(a, b)
	case ka.n != kb.n:
		return (ka.n < kb.n) != or.Desc
	}
	return (ka.s < kb.s) != or.Desc
}

// Result is one page of a list, with counts over the whole result set.
type Result struct {
	Total  int
	Rows   []*semantics.Obj
	Facets map[string]map[string]int
	// Unready counts, for the same values, those that are not ready.
	Unready map[string]map[string]int
	// Next is set when more rows follow.
	Next *Cursor
}

// FacetFields are the fields counted for every list.
var FacetFields = []string{"state", "category", "kind", "namespace", "provider", "providerconfig", "composition", "revision"}

// Query returns the page of up to limit matching objects after the cursor,
// with the total and facet counts for the whole result set.
//
// The result set is computed as a bitset: indexed keys are intersections of
// stored bitsets, and only name, text and label filters look at objects, and
// then only at those the other filters left. Totals and facets are bit
// counts. Rows are read from the ordered index from the cursor on, stopping
// when the page is full.
func (ix *Index) Query(q query.Query, after *Cursor, limit int) Result {
	return ix.QueryOrdered(q, Order{}, after, limit)
}

// QueryOrdered is Query with the rows ordered by one of Columns. There is
// no index for those orders: the matching rows are sorted for each page,
// which costs in proportion to how many match, not to the page.
func (ix *Index) QueryOrdered(q query.Query, order Order, after *Cursor, limit int) Result {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	set := ix.match(q)
	res := Result{Total: set.count()}
	res.Facets, res.Unready = ix.facets(q, set, FacetFields)
	return ix.page(set, res, order, after, limit)
}

// notReady is everything unhealthy or not ready yet. Callers hold mu.
func (ix *Index) notReady() bitset {
	var out bitset
	for _, st := range []string{"unhealthy", "unknown"} {
		if b := ix.fields["state"][st]; b != nil {
			out.or(b.bits)
		}
	}
	return out
}

// facets counts the values of the given fields among what q selects, set
// being that selection, and how many of each are not ready. This is the
// costly part of a list: it walks every value a field has. Callers hold mu.
func (ix *Index) facets(q query.Query, set bitset, fields []string) (facets, unreadies map[string]map[string]int) {
	facets, unreadies = map[string]map[string]int{}, map[string]map[string]int{}
	notReady := ix.notReady()
	for _, f := range fields {
		// A facet counts what choosing each of its values would give, so it
		// leaves its own key out of the filter: with one namespace chosen
		// the others are still there to add or to switch to.
		base := set
		if rest, changed := q.Without(facetKeys[f]...); changed {
			base = ix.match(rest)
		}
		bad := base.clone()
		bad.and(notReady)
		counts, unready := map[string]int{}, map[string]int{}
		for v, b := range ix.fields[facetField[f]] {
			if v == "" {
				continue
			}
			if n := base.countAnd(b.bits); n > 0 {
				counts[v] = n
				if u := bad.countAnd(b.bits); u > 0 && f != "state" {
					unready[v] = u
				}
			}
		}
		facets[f], unreadies[f] = counts, unready
	}
	return facets, unreadies
}

// page fills in the rows of a result: up to limit of set, in order, after
// the cursor. Callers hold mu.
func (ix *Index) page(set bitset, res Result, order Order, after *Cursor, limit int) Result {
	if res.Total == 0 || limit <= 0 {
		return res
	}
	if order.By != "" && !(order.By == "namespace" && !order.Desc) {
		type keyed struct {
			o *semantics.Obj
			k sortKey
		}
		rows := make([]keyed, 0, res.Total)
		set.each(func(s uint32) { rows = append(rows, keyed{ix.slots[s], order.key(ix.slots[s])}) })
		sort.Slice(rows, func(i, j int) bool { return order.before(rows[i].k, rows[i].o, rows[j].k, rows[j].o) })
		if after != nil {
			pivot := &semantics.Obj{Namespace: after.Namespace, Name: after.Name, Kind: after.Kind, UID: after.UID}
			pk := sortKey{after.N, after.S, after.None}
			rows = rows[sort.Search(len(rows), func(i int) bool { return order.before(pk, pivot, rows[i].k, rows[i].o) }):]
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			res.Next = &Cursor{last.o.Namespace, last.o.Name, last.o.Kind, last.o.UID, last.k.n, last.k.s, last.k.none}
		}
		res.Rows = make([]*semantics.Obj, len(rows))
		for i, r := range rows {
			res.Rows[i] = r.o
		}
		return res
	}
	// A small result is sorted directly. Walking the ordered index for it
	// would visit every object to find a handful.
	if res.Total <= sparse {
		rows := make([]*semantics.Obj, 0, res.Total)
		set.each(func(s uint32) { rows = append(rows, ix.slots[s]) })
		sort.Slice(rows, func(i, j int) bool { return less(rows[i], rows[j]) })
		if after != nil {
			pivot := &semantics.Obj{Namespace: after.Namespace, Name: after.Name, Kind: after.Kind, UID: after.UID}
			rows = rows[sort.Search(len(rows), func(i int) bool { return less(pivot, rows[i]) }):]
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			res.Next = &Cursor{Namespace: last.Namespace, Name: last.Name, Kind: last.Kind, UID: last.UID}
		}
		res.Rows = rows
		return res
	}
	visit := func(o *semantics.Obj) bool {
		if !set.has(o.Slot) {
			return true
		}
		if len(res.Rows) == limit {
			last := res.Rows[limit-1]
			res.Next = &Cursor{Namespace: last.Namespace, Name: last.Name, Kind: last.Kind, UID: last.UID}
			return false
		}
		res.Rows = append(res.Rows, o)
		return true
	}
	if after == nil {
		ix.ordered.Ascend(visit)
		return res
	}
	pivot := &semantics.Obj{Namespace: after.Namespace, Name: after.Name, Kind: after.Kind, UID: after.UID}
	ix.ordered.AscendGreaterOrEqual(pivot, func(o *semantics.Obj) bool {
		return !less(pivot, o) || visit(o) // skip the cursor row itself
	})
	return res
}

// match returns the objects a query selects. Callers hold mu.
func (ix *Index) match(q query.Query) bitset {
	set := ix.live.clone()
	// Same key: any of. Different keys: all of. Negated: none of.
	anyOf := map[string][]string{}
	var keys []string
	var scanned []query.Term // negated terms that need the object
	for _, t := range q.Terms {
		indexed := query.IsIndexed(t.Key)
		switch {
		case t.Not && indexed:
			if b := ix.fields[t.Key][query.IndexedValue(t.Key, t.Value)]; b != nil {
				set.andNot(b.bits)
			}
		case t.Not:
			scanned = append(scanned, t)
		default:
			if _, ok := anyOf[t.Key]; !ok {
				keys = append(keys, t.Key)
			}
			anyOf[t.Key] = append(anyOf[t.Key], t.Value)
		}
	}
	var scanKeys []string
	for _, k := range keys {
		if !query.IsIndexed(k) {
			scanKeys = append(scanKeys, k)
			continue
		}
		var union bitset
		for _, v := range anyOf[k] {
			if b := ix.fields[k][query.IndexedValue(k, v)]; b != nil {
				union.or(b.bits)
			}
		}
		set.and(union)
	}
	if len(scanKeys) > 0 || len(scanned) > 0 {
		set.each(func(s uint32) {
			o := ix.slots[s]
			for _, k := range scanKeys {
				ok := false
				for _, v := range anyOf[k] {
					if ok = query.MatchTerm(o, k, v); ok {
						break
					}
				}
				if !ok {
					set.clear(s)
					return
				}
			}
			for _, t := range scanned {
				if query.MatchTerm(o, t.Key, t.Value) {
					set.clear(s)
					return
				}
			}
		})
	}
	return set
}

// Value is one value of a filter key and how many objects have it.
type Value struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Values returns the values of a key among the objects q selects whose text
// contains part, those that start with it first and then the most common.
// It is what a filter offers while it is being typed, so it reads bitsets
// for the indexed keys and looks at a bounded number of objects otherwise.
func (ix *Index) Values(q query.Query, key, part string, limit int) []Value {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	set := ix.match(q)
	part = strings.ToLower(part)
	counts := map[string]int{}
	field := key
	if key == "kind" {
		field = facetKind
	}
	switch indexed := query.IsIndexed(key); {
	case indexed:
		for v, b := range ix.fields[field] {
			if v == "" || !strings.Contains(strings.ToLower(v), part) {
				continue
			}
			if n := set.countAnd(b.bits); n > 0 {
				counts[v] = n
			}
		}
	case key == "name":
		// Names are nearly unique: the first matches are as good as any.
		seen := 0
		set.each(func(s uint32) {
			if seen >= suggestScan || len(counts) >= limit*4 {
				return
			}
			seen++
			if n := ix.slots[s].Name; strings.Contains(n, part) {
				counts[n]++
			}
		})
	case key == "label":
		k, _, hasValue := strings.Cut(part, "=")
		seen := 0
		set.each(func(s uint32) {
			if seen >= suggestScan {
				return
			}
			seen++
			for _, l := range ix.slots[s].Labels {
				switch {
				case hasValue && l.K == k:
					if v := l.K + "=" + l.V; strings.Contains(strings.ToLower(v), part) {
						counts[v]++
					}
				case !hasValue && strings.Contains(strings.ToLower(l.K), part):
					counts[l.K]++
				}
			}
		})
	}
	out := make([]Value, 0, len(counts))
	for v, n := range counts {
		out = append(out, Value{v, n})
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := strings.HasPrefix(strings.ToLower(out[i].Value), part), strings.HasPrefix(strings.ToLower(out[j].Value), part)
		if pi != pj {
			return pi
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// suggestScan bounds how many objects a suggestion for a name or a label
// looks at.
const suggestScan = 50000

type errorCluster struct {
	text  string
	count int
	kinds map[string]int
}

// ErrorCluster is one failure and how many resources share it.
type ErrorCluster struct {
	ID      string         `json:"id"`
	Message string         `json:"message"`
	Count   int            `json:"count"`
	Kinds   map[string]int `json:"kinds"`
}

// Errors returns the failures unhealthy resources report, most common first,
// with the number of clusters there are in all. The counts are maintained as
// objects change, so this costs the number of distinct failures, not the
// number of objects.
func (ix *Index) Errors(limit int) ([]ErrorCluster, int) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]ErrorCluster, 0, len(ix.errors))
	for id, c := range ix.errors {
		out = append(out, ErrorCluster{ID: id, Message: c.text, Count: c.count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].ID < out[j].ID
	})
	total := len(out)
	if len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].Kinds = map[string]int{}
		for k, n := range ix.errors[out[i].ID].kinds {
			out[i].Kinds[k] = n
		}
	}
	return out, total
}

// Revision changes whenever anything in the index does.
func (ix *Index) Revision() uint64 { return ix.rev.Load() }

// Count returns how many objects match, and how many of those are not
// ready: unhealthy, or not ready yet. What is inactive or being deleted is
// neither. It is two bit counts and no facets, which is what makes it cheap
// enough to ask for once per line of a page.
func (ix *Index) Count(q query.Query) (total, unready int) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	set := ix.match(q)
	return set.count(), set.countAnd(ix.notReady())
}

// Facets counts the values of the named fields, which are among
// FacetFields, for what q selects, with the total. It is Query for a caller
// that wants those counts and no rows.
func (ix *Index) Facets(q query.Query, fields ...string) Result {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	set := ix.match(q)
	res := Result{Total: set.count()}
	res.Facets, res.Unready = ix.facets(q, set, fields)
	return res
}

// Find resolves a reference made by from, the way a tree does.
func (ix *Index) Find(from *semantics.Obj, r semantics.Ref) (*semantics.Obj, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	o := ix.resolve(from, r)
	return o, o != nil
}

// Select returns up to limit matching objects, in list order, and counts
// nothing.
func (ix *Index) Select(q query.Query, limit int) []*semantics.Obj {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	set := ix.match(q)
	return ix.page(set, Result{Total: set.count()}, Order{}, nil, limit).Rows
}

// KindByID returns one catalog entry.
func (ix *Index) KindByID(id string) (Kind, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	e, ok := ix.kinds[id]
	if !ok {
		return Kind{}, false
	}
	return e.Kind, true
}

// Changes says, for each of the last hours hours, how many objects became
// healthy in it and how many became unhealthy, the most recent hour last.
// It is read from when each object got into the state it is in now, so an
// object that changed more than once is counted once, where it ended up:
// nothing here remembers what the cluster looked like before.
func (ix *Index) Changes(now time.Time, hours int) (healthy, unhealthy []int) {
	healthy, unhealthy = make([]int, hours), make([]int, hours)
	end := now.Unix()
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, o := range ix.slots {
		if o == nil || o.Since == 0 {
			continue
		}
		// A clock a little ahead of this one still means "just now".
		ago := max(end-o.Since, 0) / 3600
		if ago >= int64(hours) {
			continue
		}
		switch at := hours - 1 - int(ago); o.State {
		case semantics.Healthy:
			healthy[at]++
		case semantics.Unhealthy:
			unhealthy[at]++
		}
	}
	return healthy, unhealthy
}
