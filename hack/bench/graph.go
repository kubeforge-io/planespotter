package main

import (
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"flag"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/kubeforge-io/planespotter/hack/internal/project"
)

func loadDump(path string) ([]project.Obj, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var objs []project.Obj
	return objs, gob.NewDecoder(f).Decode(&objs)
}

func group(apiVersion string) string {
	if i := strings.IndexByte(apiVersion, '/'); i >= 0 {
		return apiVersion[:i]
	}
	return ""
}

func unhealthy(o *project.Obj) bool {
	if o.Kind == "ConfigMap" {
		return false
	}
	return o.Ready.Status != 1 || o.Synced.Status == 0
}

// graph is the in-memory model: adjacency lists and, per node, whether it is
// unhealthy itself and how many of its descendants are.
type graph struct {
	objs     []project.Obj
	children [][]uint32
	parents  [][]uint32
	self     []bool
	desc     []int32
}

func buildGraph(objs []project.Obj) *graph {
	g := &graph{objs: objs, children: make([][]uint32, len(objs)), parents: make([][]uint32, len(objs)),
		self: make([]bool, len(objs)), desc: make([]int32, len(objs))}
	type key struct{ group, kind, ns, name string }
	ids := make(map[key]uint32, len(objs))
	for i := range objs {
		o := &objs[i]
		ids[key{group(o.APIVersion), o.Kind, o.Namespace, o.Name}] = uint32(i)
		g.self[i] = unhealthy(o)
	}
	for i := range objs {
		o := &objs[i]
		for _, r := range o.Refs {
			c, ok := ids[key{group(r.APIVersion), r.Kind, r.Namespace, r.Name}]
			if !ok && r.Namespace == "" { // a namespaced composite may omit the namespace
				c, ok = ids[key{group(r.APIVersion), r.Kind, o.Namespace, r.Name}]
			}
			if ok {
				g.children[i] = append(g.children[i], c)
				g.parents[c] = append(g.parents[c], uint32(i))
			}
		}
	}
	var walk func(i uint32) int32
	walk = func(i uint32) int32 {
		var n int32
		for _, c := range g.children[i] {
			n += walk(c)
			if g.self[c] {
				n++
			}
		}
		g.desc[i] = n
		return n
	}
	for i := range objs {
		if len(g.parents[i]) == 0 {
			walk(uint32(i))
		}
	}
	return g
}

// flip toggles a node's own health and adjusts each ancestor's count. Cost is
// the depth of the node, whatever the size of the graph.
func (g *graph) flip(i uint32) {
	delta := int32(1)
	if g.self[i] {
		delta = -1
	}
	g.self[i] = !g.self[i]
	for p := g.parents[i]; len(p) > 0; p = g.parents[p[0]] {
		g.desc[p[0]] += delta
	}
}

type nodeView struct {
	ID        uint32 `json:"id"`
	Parent    int64  `json:"parent"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Ready     int8   `json:"ready"`
	Synced    int8   `json:"synced"`
	Unhealthy int32  `json:"unhealthyDescendants"`
}

func (g *graph) subtree(root uint32) []nodeView {
	out := []nodeView{g.view(root, -1)}
	for i := 0; i < len(out); i++ {
		for _, c := range g.children[out[i].ID] {
			out = append(out, g.view(c, int64(out[i].ID)))
		}
	}
	return out
}

func (g *graph) view(i uint32, parent int64) nodeView {
	o := &g.objs[i]
	return nodeView{i, parent, o.Kind, o.Namespace, o.Name, o.Ready.Status, o.Synced.Status, g.desc[i]}
}

// deepest returns the path from root to its deepest unhealthy descendant. It
// only descends into branches that have something unhealthy in them.
func (g *graph) deepest(root uint32) []uint32 {
	var best, cur []uint32
	var walk func(i uint32)
	walk = func(i uint32) {
		cur = append(cur, i)
		if g.self[i] && len(cur) > len(best) {
			best = append(best[:0], cur...)
		}
		if g.desc[i] > 0 {
			for _, c := range g.children[i] {
				if g.self[c] || g.desc[c] > 0 {
					walk(c)
				}
			}
		}
		cur = cur[:len(cur)-1]
	}
	walk(root)
	return best
}

func (g *graph) size(i uint32) int {
	n := 1
	for _, c := range g.children[i] {
		n += g.size(c)
	}
	return n
}

type graphSide struct {
	BuildMs       float64 `json:"build_ms"`
	FlipMicros    float64 `json:"flip_us"`
	FlipBatchedUs float64 `json:"flip_batched_us,omitempty"`
	SubtreeMs     float64 `json:"subtree_ms"`
	DeepestMicros float64 `json:"deepest_failure_us"`
	FootprintMiB  float64 `json:"footprint_mib"`
}

type graphResult struct {
	Nodes        int       `json:"nodes"`
	Edges        int       `json:"edges"`
	SubtreeNodes int       `json:"subtree_nodes"`
	Memory       graphSide `json:"memory"`
	SQLite       graphSide `json:"sqlite"`
}

func us(d time.Duration, n int) float64 { return round(float64(d.Nanoseconds()) / 1e3 / float64(n)) }

func openDB(dir, name string) (*sql.DB, string, error) {
	path := filepath.Join(dir, name)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(path + suffix)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, "", err
	}
	db.SetMaxOpenConns(1)
	return db, path, nil
}

func dbSizeMiB(db *sql.DB, path string) float64 {
	db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return mib(uint64(st.Size()))
}

// runGraph compares the two graph models the handoff names: adjacency lists
// in memory with counts pushed to ancestors, and graph tables in a store
// queried with recursive CTEs.
func runGraph(args []string) error {
	fs := flag.NewFlagSet("graph", flag.ExitOnError)
	dump := fs.String("dump", "projections.gob", "projections written by bench ingest -dump")
	dir := fs.String("dir", os.TempDir(), "directory for the SQLite file")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)
	objs, err := loadDump(*dump)
	if err != nil {
		return err
	}
	var res graphResult
	res.Nodes = len(objs)

	// ---- memory ----
	before := heapLive()
	start := time.Now()
	g := buildGraph(objs)
	res.Memory.BuildMs = round(float64(time.Since(start).Microseconds()) / 1e3)
	res.Memory.FootprintMiB = mib(heapLive() - before)
	var leaves []uint32
	var root uint32
	best := 0
	for i := range objs {
		res.Edges += len(g.children[i])
		if len(g.children[i]) == 0 && len(g.parents[i]) > 0 && objs[i].Kind != "ConfigMap" {
			leaves = append(leaves, uint32(i))
		}
		if len(g.parents[i]) == 0 {
			if n := g.size(uint32(i)); n > best {
				best, root = n, uint32(i)
			}
		}
	}
	res.SubtreeNodes = best
	r := rand.New(rand.NewSource(1))
	const memFlips = 1_000_000
	picks := make([]uint32, memFlips)
	for i := range picks {
		picks[i] = leaves[r.Intn(len(leaves))]
	}
	start = time.Now()
	for _, p := range picks {
		g.flip(p)
	}
	res.Memory.FlipMicros = us(time.Since(start), memFlips)
	start = time.Now()
	for i := 0; i < 200; i++ {
		b, _ := json.Marshal(g.subtree(root))
		_ = b
	}
	res.Memory.SubtreeMs = round(us(time.Since(start), 200) / 1e3)
	start = time.Now()
	for i := 0; i < 2000; i++ {
		g.deepest(root)
	}
	res.Memory.DeepestMicros = us(time.Since(start), 2000)

	// ---- SQLite ----
	db, path, err := openDB(*dir, "graph.db")
	if err != nil {
		return err
	}
	defer db.Close()
	start = time.Now()
	if _, err := db.Exec(`CREATE TABLE nodes(id INTEGER PRIMARY KEY, kind TEXT, ns TEXT, name TEXT, ready INT, synced INT,
		unhealthy_self INT, unhealthy_desc INT);
		CREATE TABLE edges(parent INT, child INT, PRIMARY KEY(parent, child)) WITHOUT ROWID;
		CREATE INDEX edges_child ON edges(child, parent);`); err != nil {
		return err
	}
	tx, _ := db.Begin()
	insN, _ := tx.Prepare(`INSERT INTO nodes VALUES(?,?,?,?,?,?,?,?)`)
	insE, _ := tx.Prepare(`INSERT INTO edges VALUES(?,?)`)
	for i := range objs {
		o := &objs[i]
		if _, err := insN.Exec(i, o.Kind, o.Namespace, o.Name, o.Ready.Status, o.Synced.Status, g.self[i], g.desc[i]); err != nil {
			return err
		}
		for _, c := range g.children[i] {
			if _, err := insE.Exec(i, c); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	res.SQLite.BuildMs = round(float64(time.Since(start).Microseconds()) / 1e3)
	res.SQLite.FootprintMiB = dbSizeMiB(db, path)

	const flipSQL = `WITH RECURSIVE anc(id) AS (
			SELECT parent FROM edges WHERE child = ?1
			UNION SELECT e.parent FROM edges e JOIN anc ON e.child = anc.id)
		UPDATE nodes SET unhealthy_desc = unhealthy_desc + ?2 WHERE id IN (SELECT id FROM anc)`
	flip := func(tx *sql.Tx, id uint32) error {
		var self bool
		if err := tx.QueryRow(`SELECT unhealthy_self FROM nodes WHERE id = ?`, id).Scan(&self); err != nil {
			return err
		}
		delta := 1
		if self {
			delta = -1
		}
		if _, err := tx.Exec(`UPDATE nodes SET unhealthy_self = ? WHERE id = ?`, !self, id); err != nil {
			return err
		}
		_, err := tx.Exec(flipSQL, id, delta)
		return err
	}
	const sqlFlips = 4000
	start = time.Now()
	for _, p := range picks[:sqlFlips] {
		tx, _ := db.Begin()
		if err := flip(tx, p); err != nil {
			return err
		}
		tx.Commit()
	}
	res.SQLite.FlipMicros = us(time.Since(start), sqlFlips)
	start = time.Now()
	for b := 0; b < sqlFlips/200; b++ {
		tx, _ := db.Begin()
		for _, p := range picks[sqlFlips+b*200 : sqlFlips+(b+1)*200] {
			if err := flip(tx, p); err != nil {
				return err
			}
		}
		tx.Commit()
	}
	res.SQLite.FlipBatchedUs = us(time.Since(start), sqlFlips)

	const subtreeSQL = `WITH RECURSIVE sub(id, parent) AS (
			SELECT ?1, -1
			UNION ALL SELECT e.child, e.parent FROM edges e JOIN sub ON e.parent = sub.id)
		SELECT n.id, sub.parent, n.kind, n.ns, n.name, n.ready, n.synced, n.unhealthy_desc FROM sub JOIN nodes n ON n.id = sub.id`
	start = time.Now()
	for i := 0; i < 50; i++ {
		rows, err := db.Query(subtreeSQL, root)
		if err != nil {
			return err
		}
		var views []nodeView
		for rows.Next() {
			var v nodeView
			if err := rows.Scan(&v.ID, &v.Parent, &v.Kind, &v.Namespace, &v.Name, &v.Ready, &v.Synced, &v.Unhealthy); err != nil {
				return err
			}
			views = append(views, v)
		}
		rows.Close()
		b, _ := json.Marshal(views)
		_ = b
	}
	res.SQLite.SubtreeMs = round(us(time.Since(start), 50) / 1e3)

	const deepestSQL = `WITH RECURSIVE sub(id, depth) AS (
			SELECT ?1, 0
			UNION ALL SELECT e.child, sub.depth + 1 FROM edges e JOIN sub ON e.parent = sub.id
				JOIN nodes n ON n.id = e.child WHERE n.unhealthy_self = 1 OR n.unhealthy_desc > 0)
		SELECT sub.id, sub.depth FROM sub JOIN nodes n ON n.id = sub.id WHERE n.unhealthy_self = 1 ORDER BY depth DESC LIMIT 1`
	start = time.Now()
	for i := 0; i < 200; i++ {
		var id, depth int
		if err := db.QueryRow(deepestSQL, root).Scan(&id, &depth); err != nil && err != sql.ErrNoRows {
			return err
		}
	}
	res.SQLite.DeepestMicros = us(time.Since(start), 200)
	return emit(*out, res)
}
