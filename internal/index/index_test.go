package index

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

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

// The bitset path must agree with matching every object one by one.
func TestQueryAgreesWithMatcher(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	var all []*semantics.Obj
	put := func(i int) {
		o := &semantics.Obj{UID: fmt.Sprint("u", i), APIVersion: []string{"a.io/v1", "b.io/v1", "v1"}[r.Intn(3)],
			Kind: []string{"Bucket", "Queue", "XApp"}[r.Intn(3)], Namespace: []string{"", "team-a", "team-b"}[r.Intn(3)],
			Name: fmt.Sprintf("res-%03d", r.Intn(400)), Role: []string{"managed", "composite"}[r.Intn(2)], State: semantics.State(r.Intn(4)),
			Conditions: []semantics.Cond{{Type: "Ready", Status: int8(r.Intn(3) - 1)}}}
		if r.Intn(2) == 0 {
			o.Labels = []semantics.KV{{K: "team", V: []string{"a", "b"}[r.Intn(2)]}}
		}
		if o.State == semantics.Unhealthy {
			o.ErrorID = []string{"e1", "e2"}[r.Intn(2)]
		}
		ix.Put("k", o)
	}
	for i := 0; i < 600; i++ {
		put(i)
	}
	for i := 0; i < 600; i += 3 { // churn: replace some, delete some, so slots are reused
		if i%2 == 0 {
			ix.Delete("k", fmt.Sprint("u", i))
		} else {
			put(i)
		}
	}
	for i := 600; i < 700; i++ {
		put(i)
	}
	ix.ordered.Ascend(func(o *semantics.Obj) bool { all = append(all, o); return true })

	queries := []string{"", "state:unhealthy", "kind:bucket kind:Queue ns:team-a", "-role:managed ready:false", "group:a.io -state:healthy",
		"res-01", "label:team=a -label:team=b state:unknown", "-res-1 kind:XApp", "error:e1", "-error:e1 state:unhealthy", "ns:nope", "group:b.io name:res-2 -ready:unknown",
		"namespace:team-a category:managed", "-category:composite state:unhealthy state:unknown",
		"kind:Bucket.a.io", "kind:bucket.A.io kind:Queue ns:team-b", "-kind:XApp.b.io state:healthy", "kind:Bucket.nope.io"}
	for _, s := range queries {
		q, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		m := q.Compile()
		// The kind facet counts as if no kind or category were chosen.
		rest, _ := q.Without("kind", "category", query.KindInGroup)
		mk := rest.Compile()
		var want []string
		kinds, bad := map[string]int{}, map[string]int{}
		for _, o := range all {
			if m.Match(o) {
				want = append(want, o.UID)
			}
			if mk.Match(o) {
				k := semantics.Category(o) + "/" + query.KindWithGroup(o)
				kinds[k]++
				if o.State == semantics.Unhealthy || o.State == semantics.Unknown {
					bad[k]++
				}
			}
		}
		var got []string
		var cur *Cursor
		for {
			res := ix.Query(q, cur, 37)
			if !reflect.DeepEqual(res.Unready["kind"], bad) {
				t.Fatalf("%q: unready kinds %v, want %v", s, res.Unready["kind"], bad)
			}
			if res.Total != len(want) || !reflect.DeepEqual(res.Facets["kind"], kinds) {
				t.Fatalf("%q: total %d, want %d; kinds %v, want %v", s, res.Total, len(want), res.Facets["kind"], kinds)
			}
			for _, o := range res.Rows {
				got = append(got, o.UID)
			}
			if cur = res.Next; cur == nil {
				break
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: rows differ: got %d, want %d", s, len(got), len(want))
		}
	}
}

func TestErrorClustersFollowObjects(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	for i, e := range []string{"e1", "e1", "e2", ""} {
		ix.Put("k", &semantics.Obj{UID: fmt.Sprint(i), Kind: "Bucket", Name: fmt.Sprint(i), ErrorID: e, ErrorText: "text " + e})
	}
	if c, n := ix.Errors(10); n != 2 || c[0].ID != "e1" || c[0].Count != 2 || c[0].Kinds["Bucket"] != 2 {
		t.Fatalf("clusters = %+v", c)
	}
	ix.Put("k", &semantics.Obj{UID: "0", Kind: "Bucket", Name: "0"}) // recovered
	ix.Delete("k", "1")
	if c, n := ix.Errors(10); n != 1 || c[0].ID != "e2" {
		t.Fatalf("clusters after recovery = %+v", c)
	}
}

// Values is what a filter offers while it is typed: the values a key has
// among what the rest of the filter selects.
func TestValuesSuggestWithinTheFilter(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	add := func(uid, kind, ns, name, role string, labels ...semantics.KV) {
		ix.Put("k", &semantics.Obj{UID: uid, APIVersion: "a.io/v1", Kind: kind, Namespace: ns, Name: name, Role: role, State: semantics.Healthy, Labels: labels})
	}
	add("1", "Bucket", "team-a", "logs", "managed", semantics.KV{K: "env", V: "prod"})
	add("2", "Bucket", "team-a", "media", "managed", semantics.KV{K: "env", V: "dev"})
	add("3", "Bucket", "team-b", "logs-b", "managed")
	add("4", "XApp", "steam", "app", "composite")
	values := func(q, key, part string) string {
		parsed, err := query.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range ix.Values(parsed, key, part, 10) {
			out = append(out, fmt.Sprint(v.Value, ":", v.Count))
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct{ q, key, part, want string }{
		{"", "ns", "", "team-a:2 steam:1 team-b:1"},
		{"", "ns", "team", "team-a:2 team-b:1 steam:1"}, // a prefix comes before a match inside
		{"kind:Bucket", "ns", "", "team-a:2 team-b:1"},  // narrowed by the rest of the filter
		{"", "kind", "bu", "Bucket:3"},                  // as written, found without case
		{"ns:team-a", "name", "lo", "logs:1"},
		{"", "category", "", "managed:3 composite:1"},
		{"", "label", "e", "env:2"},
		{"", "label", "env=", "env=dev:1 env=prod:1"},
		{"ns:nope", "kind", "", ""},
	} {
		if got := values(tc.q, tc.key, tc.part); got != tc.want {
			t.Errorf("values(%q, %s, %q) = %q, want %q", tc.q, tc.key, tc.part, got, tc.want)
		}
	}
}

// What is switched off on purpose is not counted as unready.
func TestCountLeavesOutInactive(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	for i, st := range []semantics.State{semantics.Healthy, semantics.Unhealthy, semantics.Unknown, semantics.Inactive, semantics.Deleting} {
		ix.Put("k", &semantics.Obj{UID: fmt.Sprint(i), Kind: "K", Name: fmt.Sprint(i), State: st})
	}
	if total, unready := ix.Count(query.Query{}); total != 5 || unready != 2 {
		t.Errorf("count = %d, %d unready; want 5, 2", total, unready)
	}
	const notReady = "state:unhealthy state:unknown"
	q, _ := query.Parse(notReady)
	if n := ix.Query(q, nil, 0).Total; n != 2 {
		t.Errorf("%s selects %d, want 2", notReady, n)
	}
}

// A sidebar lists a facet's values to choose from, so a facet must keep
// offering them once one is chosen. Category and kind are one hierarchy:
// choosing in either leaves every option of both.
func TestFacetsKeepTheirOptions(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	add := func(uid, kind, ns, role string, st semantics.State) {
		ix.Put("k", &semantics.Obj{UID: uid, APIVersion: "a.io/v1", Kind: kind, Namespace: ns, Name: uid, Role: role, State: st})
	}
	add("1", "Bucket", "team-a", "managed", semantics.Healthy)
	add("2", "Bucket", "team-b", "managed", semantics.Unhealthy)
	add("3", "XApp", "team-a", "composite", semantics.Healthy)
	add("4", "XApp", "team-b", "composite", semantics.Unknown)
	facets := func(s string) Result {
		q, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return ix.Query(q, nil, 0)
	}
	for _, tc := range []struct{ q, facet, want string }{
		{"kind:XApp", "category", "map[composite:2 managed:2]"},
		{"kind:XApp", "kind", "map[composite/XApp.a.io:2 managed/Bucket.a.io:2]"},
		{"kind:XApp.a.io", "category", "map[composite:2 managed:2]"},
		{"category:managed", "kind", "map[composite/XApp.a.io:2 managed/Bucket.a.io:2]"},
		{"category:managed", "category", "map[composite:2 managed:2]"},
		{"ns:team-a", "namespace", "map[team-a:2 team-b:2]"},
		{"state:unhealthy", "state", "map[healthy:2 unhealthy:1 unknown:1]"},
		// Other facets do narrow: that is what the counts are for.
		{"kind:XApp", "namespace", "map[team-a:1 team-b:1]"},
		{"ns:team-a", "category", "map[composite:1 managed:1]"},
		{"ns:team-b kind:XApp", "category", "map[composite:1 managed:1]"},
	} {
		if got := fmt.Sprint(facets(tc.q).Facets[tc.facet]); got != tc.want {
			t.Errorf("%q: %s facet = %s, want %s", tc.q, tc.facet, got, tc.want)
		}
	}
	if got := fmt.Sprint(facets("kind:XApp").Unready["category"]); got != "map[composite:1 managed:1]" {
		t.Errorf("unready by category = %s", got)
	}
}

// Two providers can each have a Bucket. They are different kinds, counted
// apart, and a filter can name one of them.
func TestKindsOfTheSameNameInDifferentGroups(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	for i, av := range []string{"s3.aws.example.org/v1", "s3.aws.example.org/v1", "storage.gcp.example.org/v1", "v1"} {
		ix.Put("k", &semantics.Obj{UID: fmt.Sprint(i), APIVersion: av, Kind: "Bucket", Name: fmt.Sprint("b", i), Role: "managed", State: semantics.Healthy})
	}
	total := func(s string) int {
		q, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		if q.String() != s {
			t.Errorf("%q is written back as %q", s, q.String())
		}
		return ix.Query(q, nil, 0).Total
	}
	for s, want := range map[string]int{"kind:Bucket": 4, "kind:Bucket.s3.aws.example.org": 2, "kind:Bucket.storage.gcp.example.org": 1,
		"kind:Bucket.s3.aws.example.org kind:Bucket.storage.gcp.example.org": 3, "-kind:Bucket.s3.aws.example.org": 2} {
		if got := total(s); got != want {
			t.Errorf("%s selects %d, want %d", s, got, want)
		}
	}
	q, _ := query.Parse("")
	want := "map[managed/Bucket:1 managed/Bucket.s3.aws.example.org:2 managed/Bucket.storage.gcp.example.org:1]"
	if got := fmt.Sprint(ix.Query(q, nil, 0).Facets["kind"]); got != want {
		t.Errorf("kind facet = %s, want %s", got, want)
	}
}

// A provider config is its kind, group, namespace and name. "default" is
// the name of nearly every one of them, so the name alone says nothing.
func TestProviderConfigIdentity(t *testing.T) {
	ix := New()
	mr := func(uid, apiVersion, ns, name, kind string) *semantics.Obj {
		return &semantics.Obj{UID: uid, APIVersion: apiVersion, Kind: "Bucket", Namespace: ns, Name: uid, Role: semantics.RoleManaged,
			State: semantics.Healthy, ProviderConfig: name, ProviderConfigKind: kind}
	}
	ix.SetKind(Kind{ID: "mrs", Role: semantics.RoleManaged})
	// Resources can be read before the kinds of config are known.
	ix.Put("mrs", mr("early", "s3.aws.upbound.io/v1", "", "default", ""))
	if got, _ := ix.Get("early"); got.Config != "?ProviderConfig/default" {
		t.Errorf("before any kind of config is known: %q", got.Config)
	}

	for _, k := range []Kind{
		{ID: "aws.upbound.io/providerconfigs", Group: "aws.upbound.io", Kind: "ProviderConfig", Role: semantics.RoleProvider},
		{ID: "aws.m.upbound.io/providerconfigs", Group: "aws.m.upbound.io", Kind: "ProviderConfig", Namespaced: true, Role: semantics.RoleProvider},
		{ID: "aws.m.upbound.io/clusterproviderconfigs", Group: "aws.m.upbound.io", Kind: "ClusterProviderConfig", Role: semantics.RoleProvider},
		{ID: "gcp.upbound.io/providerconfigs", Group: "gcp.upbound.io", Kind: "ProviderConfig", Role: semantics.RoleProvider},
		{ID: "aws.upbound.io/providerconfigusages", Group: "aws.upbound.io", Kind: "ProviderConfigUsage", Role: semantics.RoleProvider},
	} {
		ix.SetKind(k)
	}
	ix.Put("mrs", mr("legacy", "s3.aws.upbound.io/v1", "", "default", ""))
	ix.Put("mrs", mr("cluster", "s3.aws.m.upbound.io/v1", "team-a", "default", "ClusterProviderConfig"))
	ix.Put("mrs", mr("defaulted", "s3.aws.m.upbound.io/v1", "team-a", "default", ""))
	ix.Put("mrs", mr("own", "s3.aws.m.upbound.io/v1", "team-a", "default", "ProviderConfig"))
	ix.Put("mrs", mr("other-ns", "s3.aws.m.upbound.io/v1", "team-b", "default", "ProviderConfig"))
	ix.Put("mrs", mr("gcp", "storage.gcp.upbound.io/v1", "", "default", ""))
	ix.Put("mrs", mr("azure", "storage.azure.upbound.io/v1", "", "default", ""))
	ix.Put("mrs", mr("root", "aws.upbound.io/v1", "", "default", "")) // a kind in the provider's base group itself

	for uid, want := range map[string]string{
		"early":     "ProviderConfig.aws.upbound.io/default", // named again once the kind was known
		"legacy":    "ProviderConfig.aws.upbound.io/default",
		"root":      "ProviderConfig.aws.upbound.io/default",
		"cluster":   "ClusterProviderConfig.aws.m.upbound.io/default",
		"defaulted": "ClusterProviderConfig.aws.m.upbound.io/default",
		"own":       "ProviderConfig.aws.m.upbound.io/team-a/default",
		"other-ns":  "ProviderConfig.aws.m.upbound.io/team-b/default",
		"gcp":       "ProviderConfig.gcp.upbound.io/default",
		"azure":     "?ProviderConfig/default", // no such kind of config in the cluster
	} {
		if got, _ := ix.Get(uid); got.Config != want {
			t.Errorf("%s uses %q, want %q", uid, got.Config, want)
		}
	}

	// The config objects carry the same name, so a config finds its users.
	ix.SetKind(Kind{ID: "aws.m.upbound.io/providerconfigs"})
	ix.Put("aws.m.upbound.io/providerconfigs", &semantics.Obj{UID: "pc", APIVersion: "aws.m.upbound.io/v1beta1", Kind: "ProviderConfig",
		Namespace: "team-a", Name: "default", Role: semantics.RoleProvider})
	pc, _ := ix.Get("pc")
	if pc.Config != "ProviderConfig.aws.m.upbound.io/team-a/default" {
		t.Errorf("the config itself is %q", pc.Config)
	}
	count := func(s string) int {
		q, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return ix.Query(q, nil, 0).Total
	}
	if n := count("role:managed providerconfig:default"); n != 9 {
		t.Errorf("the name alone selects %d, want all 9", n)
	}
	if n := count("role:managed config:" + pc.Config); n != 1 {
		t.Errorf("the config's own users: %d, want 1", n)
	}
	if n := count("role:managed config:ProviderConfig.aws.upbound.io/default"); n != 3 {
		t.Errorf("users of the legacy aws config: %d, want 3", n)
	}
	// The sidebar counts configs apart, the missing one included.
	q, _ := query.Parse("role:managed")
	facet := ix.Query(q, nil, 0).Facets["providerconfig"]
	if len(facet) != 6 || facet["?ProviderConfig/default"] != 1 || facet["ClusterProviderConfig.aws.m.upbound.io/default"] != 2 {
		t.Errorf("provider config facet = %v", facet)
	}
}

// Rows can come by how long ago they got into their state, or were
// created, most recent or oldest first. Pages still cover every row once.
func TestOrderedPages(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	now := time.Now().Unix()
	r := rand.New(rand.NewSource(7))
	want := map[string]bool{}
	for i := 0; i < 250; i++ {
		o := &semantics.Obj{UID: fmt.Sprint("u", i), Kind: []string{"Bucket", "Role", "Queue"}[r.Intn(3)], APIVersion: []string{"a.example.org/v1", "b.example.org/v1"}[r.Intn(2)],
			Namespace: []string{"", "a", "b"}[i%3], Name: fmt.Sprintf("n-%03d", r.Intn(120)),
			State: semantics.State(r.Intn(5)), Created: now - int64(r.Intn(40))*3600}
		// Many rows share a value, and some have none.
		if i%7 != 0 {
			o.Since = now - int64(r.Intn(12))*600
		}
		if i%5 != 0 {
			o.Summary = []string{"cannot create", "access denied", "waiting"}[r.Intn(3)]
		}
		if i%4 != 0 {
			o.Conditions = []semantics.Cond{{Type: "Ready", Status: int8(r.Intn(3) - 1)}}
		}
		ix.Put("k", o)
		want[o.UID] = true
	}
	for _, by := range Columns {
		for _, desc := range []bool{false, true} {
			order := Order{By: by, Desc: desc}
			var rows []*semantics.Obj
			var cur *Cursor
			for {
				res := ix.QueryOrdered(query.Query{}, order, cur, 37)
				rows = append(rows, res.Rows...)
				if cur = res.Next; cur == nil {
					break
				}
			}
			seen := map[string]bool{}
			for i, o := range rows {
				if seen[o.UID] {
					t.Fatalf("%+v: %s is on two pages", order, o.UID)
				}
				seen[o.UID] = true
				if i == 0 {
					continue
				}
				a, b := order.key(rows[i-1]), order.key(o)
				switch {
				case a.none && !b.none:
					t.Fatalf("%+v: a row with nothing in the column comes before one with something", order)
				case a.none || b.none:
				case a == b:
					if !less(rows[i-1], o) {
						t.Fatalf("%+v: rows %d and %d are the same in the column and not in name order", order, i-1, i)
					}
				case (a.n < b.n || a.n == b.n && a.s < b.s) == desc:
					t.Fatalf("%+v: rows %d and %d are out of order: %+v then %+v", order, i-1, i, a, b)
				}
			}
			if len(seen) != len(want) {
				t.Errorf("%+v: %d rows over all pages, want %d", order, len(seen), len(want))
			}
		}
	}
	first := func(o Order) *semantics.Obj { return ix.QueryOrdered(query.Query{}, o, nil, 1).Rows[0] }
	all := ix.Query(query.Query{}, nil, 500).Rows
	// Ascending is how a column reads: for a time the shortest, which is
	// the most recent, and for a state the worst.
	for _, o := range all {
		if o.Since > first(Order{By: "since"}).Since {
			t.Fatalf("%s changed after the row that came first", o.UID)
		}
	}
	if got := first(Order{By: "state"}).State; got != semantics.Unhealthy {
		t.Errorf("by state, %s comes first, want unhealthy", got)
	}
	if got := first(Order{By: "state", Desc: true}).State; got != semantics.Healthy {
		t.Errorf("by state turned round, %s comes first, want healthy", got)
	}
	// By namespace is the order the index keeps.
	if a, b := first(Order{By: "namespace"}), all[0]; a != b {
		t.Errorf("by namespace starts with %s, the plain list with %s", a.UID, b.UID)
	}
}

func TestChangesByTheHour(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k"})
	now := time.Unix(1_800_000_000, 0)
	put := func(name string, st semantics.State, ago time.Duration) {
		o := &semantics.Obj{UID: name, Kind: "K", Name: name, State: st}
		if ago >= 0 {
			o.Since = now.Add(-ago).Unix()
		}
		ix.Put("k", o)
	}
	put("just-now", semantics.Unhealthy, time.Minute)
	put("ahead", semantics.Unhealthy, 0)
	ix.Put("k", &semantics.Obj{UID: "future", Kind: "K", Name: "future", State: semantics.Healthy, Since: now.Unix() + 30})
	put("an-hour", semantics.Healthy, 61*time.Minute)
	put("edge", semantics.Healthy, 24*time.Hour-time.Second)
	put("too-old", semantics.Healthy, 24*time.Hour)
	put("never", semantics.Unhealthy, -1)
	// What is not ready yet, or switched off, did not become either.
	put("unknown", semantics.Unknown, time.Minute)
	put("inactive", semantics.Inactive, time.Minute)

	healthy, unhealthy := ix.Changes(now, 24)
	if len(healthy) != 24 || len(unhealthy) != 24 {
		t.Fatalf("got %d and %d hours, want 24", len(healthy), len(unhealthy))
	}
	sum := func(a []int) (n int) {
		for _, x := range a {
			n += x
		}
		return n
	}
	if unhealthy[23] != 2 || sum(unhealthy) != 2 {
		t.Errorf("unhealthy = %v, want 2 in the last hour and no others", unhealthy)
	}
	if healthy[23] != 1 || healthy[22] != 1 || healthy[0] != 1 || sum(healthy) != 3 {
		t.Errorf("healthy = %v, want one now, one an hour ago and one at the far edge", healthy)
	}
}

// Count, Select and Facets are the list's own answers without the parts
// that were not asked for: they have to agree with it.
func TestCountSelectAndFacetsAgreeWithQuery(t *testing.T) {
	ix := New()
	fill(ix, 250)
	for _, s := range []string{"", "ns:team-1", "kind:bucket ns:team-0 ns:team-2", "b-01", "-ns:team-1 b-1", "ns:nope"} {
		q, err := query.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		full := ix.Query(q, nil, 40)
		total, unready := ix.Count(q)
		if want := full.Facets["state"]["unhealthy"] + full.Facets["state"]["unknown"]; total != full.Total || unready != want {
			t.Errorf("%q: count = %d, %d unready; the list says %d, %d", s, total, unready, full.Total, want)
		}
		if got := ix.Select(q, 40); !reflect.DeepEqual(got, full.Rows) {
			t.Errorf("%q: select returns %d rows that are not the list's %d", s, len(got), len(full.Rows))
		}
		f := ix.Facets(q, "namespace")
		if f.Total != full.Total || !reflect.DeepEqual(f.Facets["namespace"], full.Facets["namespace"]) || !reflect.DeepEqual(f.Unready["namespace"], full.Unready["namespace"]) {
			t.Errorf("%q: facets = %v, the list says %v", s, f.Facets, full.Facets["namespace"])
		}
		if len(f.Facets) != 1 {
			t.Errorf("%q: asked for one facet, got %d", s, len(f.Facets))
		}
	}
}

// A value nothing has any more is forgotten: an object that fails a
// thousand different ways in turn leaves one failure behind, not a
// thousand sets that every count has to walk.
func TestValuesNothingHasAreDropped(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "k", Kind: "K"})
	for i := 0; i < 1000; i++ {
		ix.Put("k", &semantics.Obj{UID: "u", Kind: "K", Name: "n", State: semantics.Unhealthy,
			ErrorID: fmt.Sprint("e", i), Revision: fmt.Sprint("r", i)})
	}
	if e, r := len(ix.fields["error"]), len(ix.fields["revision"]); e != 1 || r != 1 {
		t.Errorf("after 1000 updates of one object: %d errors and %d revisions kept, want 1 and 1", e, r)
	}
	if got := ix.Query(query.Query{}, nil, 0).Facets["revision"]; !reflect.DeepEqual(got, map[string]int{"r999": 1}) {
		t.Errorf("revisions = %v", got)
	}
	ix.Delete("k", "u")
	for field, values := range ix.fields {
		if len(values) != 0 {
			t.Errorf("empty index still holds %d values of %s", len(values), field)
		}
	}
	// And a value that comes back is counted again.
	ix.Put("k", &semantics.Obj{UID: "u", Kind: "K", Name: "n", Revision: "r1"})
	if got := ix.Query(query.Query{}, nil, 0).Facets["revision"]; !reflect.DeepEqual(got, map[string]int{"r1": 1}) {
		t.Errorf("revisions after it came back = %v", got)
	}
}

// A kind of provider config can be discovered while resources that use it
// are already indexed, and are being read: by a request that got one from
// Get, or a page of them from a query, and no longer holds the lock. Naming
// their config again must not write to what those readers hold.
func TestNamingAConfigAgainLeavesReadersAlone(t *testing.T) {
	ix := New()
	ix.SetKind(Kind{ID: "s3.aws.upbound.io/buckets", Group: "s3.aws.upbound.io", Kind: "Bucket", Role: semantics.RoleManaged})
	const n = 200
	for i := 0; i < n; i++ {
		ix.Put("s3.aws.upbound.io/buckets", &semantics.Obj{UID: fmt.Sprint("u", i), APIVersion: "s3.aws.upbound.io/v1beta1",
			Kind: "Bucket", Role: semantics.RoleManaged, Name: fmt.Sprint("b", i), ProviderConfig: "default"})
	}
	before, _ := ix.Get("u0")
	if before.Config != "?ProviderConfig/default" {
		t.Fatalf("config %q before its kind is known", before.Config)
	}
	slot := before.Slot

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = len(before.Config) + int(before.Slot)
			}
		}
	}()
	ix.SetKind(Kind{ID: "aws.upbound.io/providerconfigs", Group: "aws.upbound.io", Kind: "ProviderConfig", Role: semantics.RoleProvider})
	close(stop)
	<-done

	if before.Config != "?ProviderConfig/default" || before.Slot != slot {
		t.Errorf("the object a reader held was changed under it: config %q, slot %d", before.Config, before.Slot)
	}
	after, ok := ix.Get("u0")
	if !ok || after.Config != "ProviderConfig.aws.upbound.io/default" {
		t.Fatalf("config %q after its kind is known", after.Config)
	}
	q, _ := query.Parse("config:ProviderConfig.aws.upbound.io/default")
	if r := ix.Query(q, nil, 10); r.Total != n {
		t.Errorf("%d of %d resources found by their config", r.Total, n)
	}
	if got := ix.Status().Objects; got != n {
		t.Errorf("%d objects", got)
	}
}

// What the index has handed out it never writes to again: a request reads an
// object it got from Get, or from a page of a list, after the lock is gone.
// This runs every way the index changes, in a random order, and compares
// every object ever seen in it with what it was when first seen. A change that edits an object in place, where it should put a copy
// in its place, fails here, and does not wait for a reader to race with it.
func TestWhatIsIndexedIsNeverWrittenTo(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	ix := New()
	kinds := []Kind{
		{ID: "s3.aws.upbound.io/buckets", Group: "s3.aws.upbound.io", Kind: "Bucket", Role: semantics.RoleManaged},
		{ID: "s3.aws.m.upbound.io/buckets", Group: "s3.aws.m.upbound.io", Kind: "Bucket", Namespaced: true, Role: semantics.RoleManaged},
		{ID: "example.org/xshops", Group: "example.org", Kind: "XShop", Role: semantics.RoleComposite},
	}
	configs := []Kind{
		{ID: "aws.upbound.io/providerconfigs", Group: "aws.upbound.io", Kind: "ProviderConfig", Role: semantics.RoleProvider},
		{ID: "aws.m.upbound.io/providerconfigs", Group: "aws.m.upbound.io", Kind: "ProviderConfig", Namespaced: true, Role: semantics.RoleProvider},
		{ID: "aws.m.upbound.io/clusterproviderconfigs", Group: "aws.m.upbound.io", Kind: "ClusterProviderConfig", Role: semantics.RoleProvider},
	}
	for _, k := range kinds {
		ix.SetKind(k)
	}
	obj := func(k Kind, i int) *semantics.Obj {
		o := &semantics.Obj{UID: fmt.Sprint(k.ID, "/", i), APIVersion: k.Group + "/v1", Kind: k.Kind, Role: k.Role,
			Name: fmt.Sprint("n", i), ProviderConfig: "default", State: semantics.State(rnd.Intn(3)),
			Labels: []semantics.KV{{K: "team", V: fmt.Sprint("t", rnd.Intn(4))}}}
		if k.Namespaced {
			o.Namespace = fmt.Sprint("ns", i%3)
		}
		if o.State == semantics.Unhealthy {
			o.ErrorText, o.ErrorID = "create failed", "e1"
		}
		if k.Role == semantics.RoleComposite {
			o.Refs = []semantics.Ref{{APIVersion: "s3.aws.upbound.io/v1", Kind: "Bucket", Name: fmt.Sprint("n", i)}}
		}
		return o
	}

	type seen struct {
		o    *semantics.Obj
		then semantics.Obj
	}
	var all []seen
	known := map[*semantics.Obj]bool{}
	checks := 0
	check := func(step string) {
		ix.Each(func(o *semantics.Obj) {
			if !known[o] {
				known[o] = true
				c := *o
				c.Labels, c.Refs = append([]semantics.KV(nil), o.Labels...), append([]semantics.Ref(nil), o.Refs...)
				all = append(all, seen{o, c})
			}
		})
		if checks++; checks%25 != 0 && step != "the last step" {
			return // comparing everything ever seen is the slow part
		}
		for _, s := range all {
			if !reflect.DeepEqual(*s.o, s.then) {
				t.Fatalf("by %s, %s was written to in place:\n was %+v\n now %+v", step, s.o.UID, s.then, *s.o)
			}
		}
	}

	for step := 0; step < 1000; step++ {
		k := kinds[rnd.Intn(len(kinds))]
		switch op := rnd.Intn(100); {
		case op < 60:
			ix.Put(k.ID, obj(k, rnd.Intn(40)))
			check("Put")
		case op < 75:
			ix.Delete(k.ID, fmt.Sprint(k.ID, "/", rnd.Intn(40)))
			check("Delete")
		case op < 85:
			// A kind of provider config comes, or changes its scope.
			c := configs[rnd.Intn(len(configs))]
			c.Namespaced = c.Namespaced != (rnd.Intn(5) == 0)
			ix.SetKind(c)
			check("SetKind of a provider config")
		case op < 90:
			ix.SetKind(k)
			ix.SetKindState(k.ID, KindFailed, "an error")
			check("SetKind and SetKindState")
		case op < 96:
			ix.BeginSync(k.ID)
			for i := 0; i < 40; i += 1 + rnd.Intn(3) {
				ix.Put(k.ID, obj(k, i))
			}
			ix.EndSync(k.ID)
			check("a full sync")
		default:
			ix.DropKind(k.ID)
			ix.SetKind(k)
			check("DropKind")
		}
	}
	check("the last step")
	if len(all) < 1000 {
		t.Errorf("only %d objects were ever indexed: the steps do not exercise the index", len(all))
	}
}
