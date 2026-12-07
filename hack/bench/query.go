package main

import (
	"container/heap"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/RoaringBitmap/roaring/v2"

	"github.com/kubeforge-io/planespotter/hack/internal/project"
)

// query is a parsed filter such as
// "kind:Bucket ns:team-01 ready:false provider:aws label:env=prod".
type query struct {
	Kind, NS, Ready, Synced, Provider string
	Labels                            []project.KV
	// After is the cursor: return rows that sort after this (ns, name).
	AfterNS, AfterName string
}

func (q query) String() string {
	var p []string
	add := func(k, v string) {
		if v != "" {
			p = append(p, k+":"+v)
		}
	}
	add("kind", q.Kind)
	add("ns", q.NS)
	add("ready", q.Ready)
	add("synced", q.Synced)
	add("provider", q.Provider)
	for _, l := range q.Labels {
		add("label", l.K+"="+l.V)
	}
	if len(p) == 0 {
		return "(all)"
	}
	return strings.Join(p, " ")
}

func providerOf(apiVersion string) string {
	for _, p := range strings.Split(group(apiVersion), ".") {
		switch p {
		case "aws", "azure", "gcp":
			return p
		}
	}
	return ""
}

func tri(s int8) string {
	switch s {
	case 1:
		return "true"
	case 0:
		return "false"
	}
	return "unknown"
}

const pageSize = 100

type row struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Ready     string `json:"ready"`
	Synced    string `json:"synced"`
}

type page struct {
	Total  int                       `json:"total"`
	Rows   []row                     `json:"rows"`
	Facets map[string]map[string]int `json:"facets"`
}

// ---- memory: one bitmap per field value ----

type memIndex struct {
	objs   []project.Obj
	all    *roaring.Bitmap
	fields map[string]map[string]*roaring.Bitmap
	// rank[i] is the position of object i in (namespace, name) order.
	rank  []uint32
	order []uint32
}

var facetFields = []string{"kind", "ns", "ready", "synced"}

func buildMemIndex(objs []project.Obj) *memIndex {
	ix := &memIndex{objs: objs, all: roaring.New(), fields: map[string]map[string]*roaring.Bitmap{}}
	set := func(field, value string, id uint32) {
		m := ix.fields[field]
		if m == nil {
			m = map[string]*roaring.Bitmap{}
			ix.fields[field] = m
		}
		b := m[value]
		if b == nil {
			b = roaring.New()
			m[value] = b
		}
		b.Add(id)
	}
	for i := range objs {
		o, id := &objs[i], uint32(i)
		ix.all.Add(id)
		set("kind", o.Kind, id)
		set("ns", o.Namespace, id)
		set("ready", tri(o.Ready.Status), id)
		set("synced", tri(o.Synced.Status), id)
		if p := providerOf(o.APIVersion); p != "" {
			set("provider", p, id)
		}
		for _, l := range o.Labels {
			set("label", l.K+"="+l.V, id)
		}
	}
	order := make([]uint32, len(objs))
	for i := range order {
		order[i] = uint32(i)
	}
	sort.Slice(order, func(a, b int) bool { return less(&objs[order[a]], &objs[order[b]]) })
	ix.order = order
	ix.rank = make([]uint32, len(objs))
	for pos, id := range order {
		ix.rank[id] = uint32(pos)
	}
	return ix
}

func less(a, b *project.Obj) bool {
	if a.Namespace != b.Namespace {
		return a.Namespace < b.Namespace
	}
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	return a.UID < b.UID
}

// rankHeap keeps the pageSize lowest-ranked ids seen so far.
type rankHeap struct {
	ids  []uint32
	rank []uint32
}

func (h rankHeap) Len() int           { return len(h.ids) }
func (h rankHeap) Less(i, j int) bool { return h.rank[h.ids[i]] > h.rank[h.ids[j]] }
func (h rankHeap) Swap(i, j int)      { h.ids[i], h.ids[j] = h.ids[j], h.ids[i] }
func (h *rankHeap) Push(x any)        { h.ids = append(h.ids, x.(uint32)) }
func (h *rankHeap) Pop() any {
	x := h.ids[len(h.ids)-1]
	h.ids = h.ids[:len(h.ids)-1]
	return x
}

func (ix *memIndex) run(q query) page {
	res := ix.all
	and := func(field, value string) {
		if value == "" {
			return
		}
		b := ix.fields[field][value]
		if b == nil {
			b = roaring.New()
		}
		res = roaring.And(res, b)
	}
	and("kind", q.Kind)
	and("ns", q.NS)
	and("ready", q.Ready)
	and("synced", q.Synced)
	and("provider", q.Provider)
	for _, l := range q.Labels {
		and("label", l.K+"="+l.V)
	}
	p := page{Total: int(res.GetCardinality()), Facets: map[string]map[string]int{}}
	for _, f := range facetFields {
		counts := map[string]int{}
		for v, b := range ix.fields[f] {
			if n := res.AndCardinality(b); n > 0 {
				counts[v] = int(n)
			}
		}
		p.Facets[f] = counts
	}
	// The page is the pageSize lowest ranks after the cursor: one pass over
	// the result set, never over the corpus.
	minRank := -1
	if q.AfterName != "" {
		cur := project.Obj{Namespace: q.AfterNS, Name: q.AfterName, UID: "\xff"}
		minRank = sort.Search(len(ix.order), func(i int) bool { return less(&cur, &ix.objs[ix.order[i]]) }) - 1
	}
	h := &rankHeap{rank: ix.rank}
	it := res.Iterator()
	for it.HasNext() {
		id := it.Next()
		if minRank >= 0 && int(ix.rank[id]) <= minRank {
			continue
		}
		if len(h.ids) < pageSize {
			heap.Push(h, id)
		} else if ix.rank[id] < ix.rank[h.ids[0]] {
			h.ids[0] = id
			heap.Fix(h, 0)
		}
	}
	sort.Slice(h.ids, func(a, b int) bool { return ix.rank[h.ids[a]] < ix.rank[h.ids[b]] })
	for _, id := range h.ids {
		o := &ix.objs[id]
		p.Rows = append(p.Rows, row{o.Kind, o.Namespace, o.Name, tri(o.Ready.Status), tri(o.Synced.Status)})
	}
	return p
}

// ---- SQLite: indexed columns and a label table ----

func buildSQLIndex(db *sql.DB, objs []project.Obj) error {
	if _, err := db.Exec(`CREATE TABLE objects(id INTEGER PRIMARY KEY, kind TEXT, ns TEXT, name TEXT, ready TEXT, synced TEXT, provider TEXT);
		CREATE TABLE labels(k TEXT, v TEXT, id INT, PRIMARY KEY(k, v, id)) WITHOUT ROWID;`); err != nil {
		return err
	}
	tx, _ := db.Begin()
	insO, _ := tx.Prepare(`INSERT INTO objects VALUES(?,?,?,?,?,?,?)`)
	insL, _ := tx.Prepare(`INSERT OR IGNORE INTO labels VALUES(?,?,?)`)
	for i := range objs {
		o := &objs[i]
		if _, err := insO.Exec(i, o.Kind, o.Namespace, o.Name, tri(o.Ready.Status), tri(o.Synced.Status), providerOf(o.APIVersion)); err != nil {
			return err
		}
		for _, l := range o.Labels {
			if _, err := insL.Exec(l.K, l.V, i); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err := db.Exec(`CREATE INDEX o_sort ON objects(ns, name);
		CREATE INDEX o_kind ON objects(kind, ns, name);
		CREATE INDEX o_ready ON objects(ready, ns, name);
		CREATE INDEX o_synced ON objects(synced, ns, name);
		CREATE INDEX o_provider ON objects(provider, ns, name);
		ANALYZE;`)
	return err
}

func runSQL(db *sql.DB, q query) (page, error) {
	var where []string
	var args []any
	add := func(col, v string) {
		if v != "" {
			where = append(where, col+" = ?")
			args = append(args, v)
		}
	}
	add("kind", q.Kind)
	add("ns", q.NS)
	add("ready", q.Ready)
	add("synced", q.Synced)
	add("provider", q.Provider)
	for _, l := range q.Labels {
		where = append(where, "id IN (SELECT id FROM labels WHERE k = ? AND v = ?)")
		args = append(args, l.K, l.V)
	}
	cond := "1=1"
	if len(where) > 0 {
		cond = strings.Join(where, " AND ")
	}
	p := page{Facets: map[string]map[string]int{}}
	if err := db.QueryRow("SELECT count(*) FROM objects WHERE "+cond, args...).Scan(&p.Total); err != nil {
		return p, err
	}
	for _, f := range facetFields {
		rows, err := db.Query(fmt.Sprintf("SELECT %s, count(*) FROM objects WHERE %s GROUP BY 1", f, cond), args...)
		if err != nil {
			return p, err
		}
		counts := map[string]int{}
		for rows.Next() {
			var v string
			var n int
			rows.Scan(&v, &n)
			counts[v] = n
		}
		rows.Close()
		p.Facets[f] = counts
	}
	pageCond, pageArgs := cond, args
	if q.AfterName != "" {
		pageCond += " AND (ns, name) > (?, ?)"
		pageArgs = append(append([]any{}, args...), q.AfterNS, q.AfterName)
	}
	rows, err := db.Query(fmt.Sprintf("SELECT kind, ns, name, ready, synced FROM objects WHERE %s ORDER BY ns, name LIMIT %d", pageCond, pageSize), pageArgs...)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var r row
		rows.Scan(&r.Kind, &r.Namespace, &r.Name, &r.Ready, &r.Synced)
		p.Rows = append(p.Rows, r)
	}
	return p, nil
}

type querySide struct {
	BuildMs      float64                `json:"build_ms"`
	FootprintMiB float64                `json:"footprint_mib"`
	Overall      percentiles            `json:"overall"`
	ByShape      map[string]percentiles `json:"by_shape"`
}

type queryResult struct {
	Objects int       `json:"objects"`
	Queries int       `json:"queries"`
	Memory  querySide `json:"memory"`
	SQLite  querySide `json:"sqlite"`
}

type shaped struct {
	shape string
	q     query
}

// workload builds a deterministic mix of filters, from one selective term to
// no filter at all, half of them with a cursor into the middle of the result.
func workload(objs []project.Obj, n int) []shaped {
	r := rand.New(rand.NewSource(42))
	pick := func() *project.Obj { return &objs[r.Intn(len(objs))] }
	var out []shaped
	for i := 0; i < n; i++ {
		o := pick()
		var s shaped
		switch i % 9 {
		case 0:
			s = shaped{"kind", query{Kind: o.Kind}}
		case 1:
			s = shaped{"kind ns", query{Kind: o.Kind, NS: o.Namespace}}
		case 2:
			s = shaped{"ns ready:false", query{NS: o.Namespace, Ready: "false"}}
		case 3:
			s = shaped{"ready:false", query{Ready: "false"}}
		case 4:
			s = shaped{"synced:false provider", query{Synced: "false", Provider: []string{"aws", "azure", "gcp"}[r.Intn(3)]}}
		case 5:
			s = shaped{"label ready:false", query{Ready: "false", Labels: []project.KV{{K: "env", V: "prod"}}}}
		case 6:
			s = shaped{"kind ns ready provider label", query{Kind: o.Kind, NS: o.Namespace, Ready: "false", Provider: providerOf(o.APIVersion),
				Labels: []project.KV{{K: "env", V: "prod"}}}}
		case 7:
			s = shaped{"(all)", query{}}
		case 8:
			s = shaped{"label team", query{Labels: []project.KV{{K: "team", V: fmt.Sprintf("team-%02d", r.Intn(20))}}}}
		}
		if r.Intn(2) == 0 {
			c := pick()
			s.q.AfterNS, s.q.AfterName = c.Namespace, c.Name
		}
		out = append(out, s)
	}
	return out
}

func timeQueries(w []shaped, run func(query) (page, error)) (percentiles, map[string]percentiles, error) {
	var all lat
	by := map[string]*lat{}
	for _, s := range w {
		start := time.Now()
		p, err := run(s.q)
		if err != nil {
			return percentiles{}, nil, err
		}
		b, _ := json.Marshal(p)
		_ = b
		d := time.Since(start)
		all.add(d)
		if by[s.shape] == nil {
			by[s.shape] = &lat{}
		}
		by[s.shape].add(d)
	}
	shapes := map[string]percentiles{}
	for k, l := range by {
		shapes[k] = l.report()
	}
	return all.report(), shapes, nil
}

// runQuery compares filtered, faceted, paginated lists served from bitmap
// indexes in memory with the same lists served from indexed SQLite tables.
func runQuery(args []string) error {
	fs := flag.NewFlagSet("query", flag.ExitOnError)
	dump := fs.String("dump", "projections.gob", "projections written by bench ingest -dump")
	dir := fs.String("dir", os.TempDir(), "directory for the SQLite file")
	n := fs.Int("queries", 1800, "queries to run against each side")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)
	objs, err := loadDump(*dump)
	if err != nil {
		return err
	}
	res := queryResult{Objects: len(objs), Queries: *n}
	w := workload(objs, *n)

	before := heapLive()
	start := time.Now()
	ix := buildMemIndex(objs)
	res.Memory.BuildMs = round(float64(time.Since(start).Microseconds()) / 1e3)
	res.Memory.FootprintMiB = mib(heapLive() - before)
	res.Memory.Overall, res.Memory.ByShape, _ = timeQueries(w, func(q query) (page, error) { return ix.run(q), nil })

	db, path, err := openDB(*dir, "query.db")
	if err != nil {
		return err
	}
	defer db.Close()
	start = time.Now()
	if err := buildSQLIndex(db, objs); err != nil {
		return err
	}
	res.SQLite.BuildMs = round(float64(time.Since(start).Microseconds()) / 1e3)
	res.SQLite.FootprintMiB = dbSizeMiB(db, path)
	if res.SQLite.Overall, res.SQLite.ByShape, err = timeQueries(w, func(q query) (page, error) { return runSQL(db, q) }); err != nil {
		return err
	}
	return emit(*out, res)
}
