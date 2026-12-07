package index

import (
	"fmt"
	"testing"

	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

func fill(ix *Index, n int) {
	ix.SetKind(Kind{ID: "g/buckets", Kind: "Bucket", Role: "managed"})
	ix.BeginSync("g/buckets")
	for i := 0; i < n; i++ {
		state := semantics.Healthy
		if i%4 == 0 {
			state = semantics.Unhealthy
		}
		ix.Put("g/buckets", &semantics.Obj{UID: fmt.Sprint("u", i), Kind: "Bucket", Role: "managed",
			Namespace: fmt.Sprintf("team-%d", i%3), Name: fmt.Sprintf("b-%03d", i), State: state})
	}
	ix.EndSync("g/buckets")
}

func TestPagesCoverTheResultOnceAndInOrder(t *testing.T) {
	ix := New()
	fill(ix, 250)
	q, _ := query.Parse("state:healthy")
	var cur *Cursor
	seen := map[string]bool{}
	var prev *semantics.Obj
	for pages := 0; ; pages++ {
		r := ix.Query(q, cur, 40)
		if r.Total != 187 {
			t.Fatalf("total %d", r.Total)
		}
		for _, o := range r.Rows {
			if seen[o.UID] {
				t.Fatalf("%s appears twice", o.UID)
			}
			seen[o.UID] = true
			if prev != nil && !less(prev, o) {
				t.Fatalf("%s/%s after %s/%s", o.Namespace, o.Name, prev.Namespace, prev.Name)
			}
			prev = o
		}
		if r.Next == nil {
			break
		}
		cur = r.Next
	}
	if len(seen) != 187 {
		t.Errorf("paged through %d rows", len(seen))
	}
}

func TestFacetsCountTheWholeResult(t *testing.T) {
	ix := New()
	fill(ix, 250)
	q, _ := query.Parse("ns:team-0")
	r := ix.Query(q, nil, 10)
	if r.Total != 84 || r.Facets["namespace"]["team-0"] != 84 || r.Facets["state"]["unhealthy"]+r.Facets["state"]["healthy"] != 84 {
		t.Errorf("total %d facets %v", r.Total, r.Facets)
	}
}

func TestResyncRemovesWhatWasDeletedMeanwhile(t *testing.T) {
	ix := New()
	fill(ix, 10)
	ix.BeginSync("g/buckets")
	for i := 0; i < 7; i++ {
		ix.Put("g/buckets", &semantics.Obj{UID: fmt.Sprint("u", i), Kind: "Bucket", Name: fmt.Sprintf("b-%03d", i)})
	}
	ix.EndSync("g/buckets")
	if s := ix.Status(); s.Objects != 7 {
		t.Errorf("%d objects after resync", s.Objects)
	}
	if _, ok := ix.Get("u9"); ok {
		t.Error("u9 survived a resync that did not list it")
	}
}

func TestUpdateReplacesInOrder(t *testing.T) {
	ix := New()
	fill(ix, 5)
	ix.Put("g/buckets", &semantics.Obj{UID: "u1", Kind: "Bucket", Namespace: "team-1", Name: "b-001", State: semantics.Unhealthy})
	r := ix.Query(query.Query{}, nil, 100)
	if r.Total != 5 || len(r.Rows) != 5 {
		t.Errorf("total %d rows %d", r.Total, len(r.Rows))
	}
	ix.Delete("g/buckets", "u1")
	ix.DropKind("g/buckets")
	if s := ix.Status(); s.Objects != 0 || s.KindTotal != 0 {
		t.Errorf("after drop: %+v", s)
	}
}

func TestStatus(t *testing.T) {
	ix := New()
	if ix.Status().State != "discovering" {
		t.Error("a new index should be discovering")
	}
	ix.SetKind(Kind{ID: "g/a"})
	ix.SetKind(Kind{ID: "g/b"})
	ix.SetDiscovered()
	if ix.Status().State != "syncing" {
		t.Error("pending kinds mean syncing")
	}
	ix.BeginSync("g/a")
	ix.EndSync("g/a")
	ix.SetKindState("g/b", KindForbidden, "forbidden")
	if s := ix.Status(); s.State != "ready" || s.Kinds["forbidden"] != 1 {
		t.Errorf("status %+v", s)
	}
}

func TestTreeAndAncestors(t *testing.T) {
	ix := New()
	for _, k := range []Kind{{ID: "x/claims", Group: "x", Kind: "App"}, {ID: "x/xapps", Group: "x", Kind: "XApp"}, {ID: "p/buckets", Group: "p", Kind: "Bucket"}} {
		ix.SetKind(k)
		ix.BeginSync(k.ID)
	}
	ref := func(av, kind, ns, name string) semantics.Ref {
		return semantics.Ref{APIVersion: av, Kind: kind, Namespace: ns, Name: name}
	}
	ix.Put("x/claims", &semantics.Obj{UID: "c", APIVersion: "x/v1", Kind: "App", Namespace: "team", Name: "app",
		Refs: []semantics.Ref{ref("x/v1", "XApp", "", "app-x")}})
	// The composite is cluster-scoped; its refs name no namespace.
	ix.Put("x/xapps", &semantics.Obj{UID: "x", APIVersion: "x/v1", Kind: "XApp", Name: "app-x", Refs: []semantics.Ref{
		ref("p/v1beta1", "Bucket", "", "b1"), ref("p/v1beta1", "Bucket", "", "gone"), ref("v1", "Secret", "team", "conn"),
		ref("other/v1", "Thing", "", "t"), ref("p/v1", "Bucket", "", ""), ref("x/v1", "App", "team", "app")}})
	ix.Put("p/buckets", &semantics.Obj{UID: "b1", APIVersion: "p/v1", Kind: "Bucket", Name: "b1"})
	for _, id := range []string{"x/claims", "x/xapps", "p/buckets"} {
		ix.EndSync(id)
	}

	nodes, more, ok := ix.Tree("c", 100)
	if !ok || more || len(nodes) != 6 {
		t.Fatalf("tree: ok=%v more=%v nodes=%d", ok, more, len(nodes))
	}
	want := []string{"", "", "", MissingNotFound, MissingSecret, MissingNotFollowed}
	for i, n := range nodes {
		if n.Missing != want[i] || (n.Obj == nil) != (want[i] != "") {
			t.Errorf("node %d: missing=%q obj=%v", i, n.Missing, n.Obj)
		}
	}
	if nodes[2].Obj.UID != "b1" || nodes[2].Parent != 1 || nodes[1].Parent != 0 {
		t.Errorf("shape: %+v", nodes)
	}
	if _, more, _ := ix.Tree("c", 3); !more {
		t.Error("a capped tree must say there is more")
	}
	if a := ix.Ancestors("b1"); len(a) != 2 || a[0].UID != "x" || a[1].UID != "c" {
		t.Errorf("ancestors = %v", a)
	}
	ix.Delete("x/xapps", "x")
	if a := ix.Ancestors("b1"); len(a) != 0 {
		t.Errorf("ancestors after delete = %v", a)
	}
}
