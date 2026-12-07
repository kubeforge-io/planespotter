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
