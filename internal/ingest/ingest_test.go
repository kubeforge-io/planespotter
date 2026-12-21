package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/kubeforge-io/planespotter/internal/semantics"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"k8s.io/client-go/rest"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/query"
)

// fake is an API server with CRDs and one collection per path. It serves
// lists, and watches fed from a channel per path.
type fake struct {
	t         *testing.T
	streaming bool
	mu        sync.Mutex
	lists     map[string][]map[string]any
	forbidden map[string]bool
	events    map[string]chan map[string]any
	methods   map[string]int
	// down makes every request fail and ends open watches, as an API
	// server that is restarting does. hits counts requests per path.
	down atomic.Bool
	hits map[string]int
}

func crdObj(group, kind, plural, category string) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"name": plural + "." + group, "resourceVersion": "1"},
		"spec": map[string]any{"group": group, "scope": "Cluster",
			"names":    map[string]any{"kind": kind, "plural": plural, "categories": []string{category}},
			"versions": []map[string]any{{"name": "v1alpha1", "served": true, "storage": false}, {"name": "v1", "served": true, "storage": true}}},
		"status": map[string]any{"conditions": []map[string]any{{"type": "Established", "status": "True"}}},
	}
}

func mr(kind, name, uid, ready string) map[string]any {
	return map[string]any{"apiVersion": "aws.example.org/v1", "kind": kind,
		"metadata": map[string]any{"name": name, "uid": uid, "resourceVersion": "5"},
		"spec":     map[string]any{"forProvider": map[string]any{"password": "hunter2"}},
		"status":   map[string]any{"conditions": []map[string]any{{"type": "Ready", "status": ready}, {"type": "Synced", "status": "True"}}}}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.methods[r.Method]++
	if f.hits != nil {
		f.hits[r.URL.Path]++
	}
	f.mu.Unlock()
	if f.down.Load() {
		http.Error(w, `{"message":"the server is currently unable to handle the request"}`, http.StatusServiceUnavailable)
		return
	}
	f.mu.Lock()
	items, ok := f.lists[r.URL.Path]
	denied := f.forbidden[r.URL.Path]
	ch := f.events[r.URL.Path]
	f.mu.Unlock()
	q := r.URL.Query()
	switch {
	case denied:
		http.Error(w, `{"message":"forbidden"}`, http.StatusForbidden)
		return
	case !ok:
		http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
		return
	}
	enc := json.NewEncoder(w)
	if q.Get("watch") != "true" {
		enc.Encode(map[string]any{"metadata": map[string]any{"resourceVersion": "10"}, "items": items})
		return
	}
	if q.Get("sendInitialEvents") == "true" {
		if !f.streaming {
			http.Error(w, `{"message":"sendInitialEvents is not supported"}`, http.StatusBadRequest)
			return
		}
		for _, it := range items {
			enc.Encode(map[string]any{"type": "ADDED", "object": it})
		}
		enc.Encode(map[string]any{"type": "BOOKMARK", "object": map[string]any{"metadata": map[string]any{
			"resourceVersion": "10", "annotations": map[string]string{initialEventsEnd: "true"}}}})
		return // the follower resumes with a plain watch
	}
	w.(http.Flusher).Flush()
	gone := time.NewTicker(2 * time.Millisecond)
	defer gone.Stop()
	for {
		select {
		case ev := <-ch:
			enc.Encode(ev)
			w.(http.Flusher).Flush()
		case <-gone.C:
			if f.down.Load() {
				panic(http.ErrAbortHandler) // drop the connection mid-stream
			}
		case <-r.Context().Done():
			return
		}
	}
}

func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestIngest(t *testing.T) {
	for _, streaming := range []bool{true, false} {
		t.Run(fmt.Sprintf("streaming=%v", streaming), func(t *testing.T) {
			const crds = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions"
			const buckets = "/apis/aws.example.org/v1/buckets"
			const queues = "/apis/aws.example.org/v1/queues"
			other := crdObj("example.org", "Widget", "widgets", "all") // not Crossplane: never followed
			f := &fake{t: t, streaming: streaming, methods: map[string]int{},
				lists: map[string][]map[string]any{
					crds:    {crdObj("aws.example.org", "Bucket", "buckets", "managed"), crdObj("aws.example.org", "Queue", "queues", "managed"), other},
					buckets: {mr("Bucket", "a", "u-a", "True"), mr("Bucket", "b", "u-b", "False")},
					queues:  {},
				},
				forbidden: map[string]bool{queues: true},
				events:    map[string]chan map[string]any{crds: make(chan map[string]any), buckets: make(chan map[string]any)},
			}
			srv := httptest.NewServer(f)
			defer srv.Close()
			c, err := kube.New(&rest.Config{Host: srv.URL}, kube.Options{})
			if err != nil {
				t.Fatal(err)
			}
			ix := index.New()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go New(c, ix, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{}).Run(ctx)

			wait(t, "ready", func() bool { return ix.Status().State == "ready" })
			st := ix.Status()
			if st.Objects != 2 || st.KindTotal != 2 || st.Kinds["synced"] != 1 || st.Kinds["forbidden"] != 1 {
				t.Fatalf("status = %+v", st)
			}
			unhealthy, _ := query.Parse("state:unhealthy")
			if res := ix.Query(unhealthy, nil, 10); res.Total != 1 || res.Rows[0].Name != "b" || res.Rows[0].Role != "managed" {
				t.Fatalf("unhealthy = %+v", res)
			}

			f.events[buckets] <- map[string]any{"type": "MODIFIED", "object": mr("Bucket", "b", "u-b", "True")}
			f.events[buckets] <- map[string]any{"type": "DELETED", "object": mr("Bucket", "a", "u-a", "True")}
			f.events[buckets] <- map[string]any{"type": "ADDED", "object": mr("Bucket", "c", "u-c", "True")}
			wait(t, "watch events", func() bool {
				_, a := ix.Get("u-a")
				_, c := ix.Get("u-c")
				return !a && c && ix.Query(unhealthy, nil, 10).Total == 0
			})

			// An expired watch lists again, and what vanished meanwhile is dropped.
			f.mu.Lock()
			f.lists[buckets] = []map[string]any{mr("Bucket", "c", "u-c", "True")}
			f.mu.Unlock()
			f.events[buckets] <- map[string]any{"type": "ERROR", "object": map[string]any{"code": 410}}
			wait(t, "resync", func() bool { _, b := ix.Get("u-b"); return !b && ix.Status().Objects == 1 })

			// Deleting the CRD drops the kind and its objects.
			f.events[crds] <- map[string]any{"type": "DELETED", "object": f.lists[crds][0]}
			wait(t, "kind dropped", func() bool { return ix.Status().Objects == 0 && ix.Status().KindTotal == 1 })

			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.methods) != 1 || f.methods["GET"] == 0 {
				t.Fatalf("methods sent = %v, want only GET", f.methods)
			}
		})
	}
}

// Which CRDs are followed, and as what, is decided from the CRD alone.
func TestRoleOfACRD(t *testing.T) {
	mk := func(group, kind string, owners []string, cats ...string) *crd {
		c := &crd{}
		c.Spec.Group, c.Spec.Names.Kind, c.Spec.Names.Categories = group, kind, cats
		for _, o := range owners {
			c.Metadata.OwnerReferences = append(c.Metadata.OwnerReferences, struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			}{Kind: o, Name: "x"})
		}
		return c
	}
	for _, tc := range []struct {
		name string
		c    *crd
		want string
	}{
		{"managed resource", mk("s3.aws.upbound.io", "Bucket", []string{"Provider"}, "crossplane", "managed", "aws"), semantics.RoleManaged},
		{"provider config", mk("aws.upbound.io", "ProviderConfig", nil, "crossplane", "provider", "aws"), semantics.RoleProvider},
		// Upbound's AWS, Azure and GCP providers name the category differently.
		{"provider config, other category", mk("azure.m.upbound.io", "ClusterProviderConfig", []string{"Provider"}, "crossplane", "providerconfig", "azure"), semantics.RoleProvider},
		{"provider config, no category", mk("acme.example.org", "ProviderConfig", []string{"Provider"}), semantics.RoleProvider},
		{"a config in a crossplane.io group", mk("kubernetes.crossplane.io", "ProviderConfig", []string{"Provider"}, "crossplane", "provider", "kubernetes"), semantics.RoleProvider},
		{"a ProviderConfig nobody's provider installed", mk("acme.example.org", "ProviderConfig", nil), ""},
		{"provider config usage", mk("aws.upbound.io", "ProviderConfigUsage", nil, "crossplane", "provider", "aws"), ""},
		{"provider config usage, other category", mk("azure.m.upbound.io", "ProviderConfigUsage", []string{"Provider"}, "crossplane", "providerconfig", "azure"), ""},
		{"Crossplane's own", mk("pkg.crossplane.io", "Provider", nil), semantics.RoleCore},
		// The schema of a function's input: never an object, never readable.
		{"function input by group", mk("gotemplating.fn.crossplane.io", "GoTemplate", nil), ""},
		{"function input by owner", mk("template.fn.example.org", "Input", []string{"FunctionRevision"}), ""},
		{"somebody else's", mk("cert-manager.io", "Certificate", nil), ""},
	} {
		if got := tc.c.role(); got != tc.want {
			t.Errorf("%s: role %q, want %q", tc.name, got, tc.want)
		}
	}
}

// While the API server is down a kind is asked for less and less often,
// and when it is back the watch continues without listing again.
func TestOutageBacksOffAndRecovers(t *testing.T) {
	const crds = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions"
	const buckets = "/apis/aws.example.org/v1/buckets"
	f := &fake{t: t, streaming: true, methods: map[string]int{}, hits: map[string]int{},
		lists: map[string][]map[string]any{
			crds:    {crdObj("aws.example.org", "Bucket", "buckets", "managed")},
			buckets: {mr("Bucket", "a", "u-a", "True")},
		},
		events: map[string]chan map[string]any{crds: make(chan map[string]any), buckets: make(chan map[string]any)},
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := kube.New(&rest.Config{Host: srv.URL}, kube.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ix := index.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const retry = 20 * time.Millisecond
	go New(c, ix, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Retry: retry}).Run(ctx)
	wait(t, "ready", func() bool { return ix.Status().State == "ready" })
	hits := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.hits[buckets]
	}
	before := hits()

	f.down.Store(true)
	wait(t, "the kind to be reported as failing", func() bool { return ix.Status().Kinds["failed"] == 1 })
	// What was read stays served, and the index does not turn unready.
	if st := ix.Status(); st.Objects != 1 || st.State != "ready" {
		t.Fatalf("during the outage: %+v", st)
	}
	// 30 times the first delay. Without backoff that is some 25 attempts;
	// doubling from 20ms allows 5 (at 0, 20, 60, 140 and 300ms, plus jitter).
	time.Sleep(30 * retry)
	if n := hits() - before; n > 8 {
		t.Errorf("%d requests for one kind in %v of outage: the retries do not back off", n, 30*retry)
	}

	f.down.Store(false)
	wait(t, "the kind to be followed again", func() bool { return ix.Status().Kinds["synced"] == 1 })
	f.events[buckets] <- map[string]any{"type": "ADDED", "object": mr("Bucket", "b", "u-b", "True")}
	wait(t, "an event after the outage", func() bool { _, ok := ix.Get("u-b"); return ok })
	if _, ok := ix.Get("u-a"); !ok {
		t.Error("what was known before the outage is gone")
	}
}

// A kind that is stopped has no follower any more by the time stop returns,
// in whatever state it was: here in a first sync that never completes. So
// its slot is back, where with the slots gone no kind would sync again, and
// nothing of it can be written into a kind started under the same name.
func TestStoppedKindIsGoneWhenStopReturns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done() // a list that never completes
	}))
	defer srv.Close()
	c, err := kube.New(&rest.Config{Host: srv.URL}, kube.Options{})
	if err != nil {
		t.Fatal(err)
	}
	g := New(c, index.New(), slog.New(slog.NewTextHandler(io.Discard, nil)), Options{SyncConcurrency: 1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const name = "buckets.aws.example.org"
	k := index.Kind{ID: "aws.example.org/buckets", Group: "aws.example.org", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged}
	returned := func(w *worker) bool {
		select {
		case <-w.done:
			return true
		default:
			return false
		}
	}
	worker := func() *worker {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.workers[name]
	}

	g.start(ctx, name, k, "/apis/aws.example.org/v1/buckets", "", "")
	wait(t, "the sync to take its slot", func() bool { return len(g.slots) == 1 })
	first := worker()
	g.stop(name)
	if !returned(first) || len(g.slots) != 0 {
		t.Fatalf("stop returned while the follower was still there: returned %v, %d slots taken", returned(first), len(g.slots))
	}

	// The same holds for a kind that is started again because it changed.
	g.start(ctx, name, k, "/apis/aws.example.org/v1/buckets", "", "")
	wait(t, "the sync to take its slot", func() bool { return len(g.slots) == 1 })
	second := worker()
	k.Version = "v2"
	g.start(ctx, name, k, "/apis/aws.example.org/v2/buckets", "", "")
	if !returned(second) {
		t.Error("the kind was started again while its previous follower was still there")
	}
	wait(t, "the new follower to take the slot", func() bool { return len(g.slots) == 1 })
	g.stop(name)
	if len(g.slots) != 0 {
		t.Errorf("%d slots taken with no kind left", len(g.slots))
	}
}

// A list that breaks part-way, as one cut off by a proxy or by an API server
// that is shutting down, is a failure like any other: it is asked for again
// after a delay that grows, not at once and for as long as it keeps breaking.
// Each attempt reads the whole kind from the API server.
func TestBrokenListBacksOff(t *testing.T) {
	for _, mode := range []string{"streaming list", "paged list"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "paged list" && r.URL.Query().Get("sendInitialEvents") == "true" {
					http.Error(w, `{"message":"sendInitialEvents is not supported"}`, http.StatusBadRequest)
					return
				}
				hits.Add(1)
				if mode == "paged list" {
					fmt.Fprint(w, `{"metadata":{"resourceVersion":"10"},"items":[{"metadata":{"name":"a","uid":"u-a"}},`)
				} else {
					json.NewEncoder(w).Encode(map[string]any{"type": "ADDED", "object": mr("Bucket", "a", "u-a", "True")})
				}
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler) // the connection drops before the list is complete
			}))
			defer srv.Close()
			c, err := kube.New(&rest.Config{Host: srv.URL}, kube.Options{})
			if err != nil {
				t.Fatal(err)
			}
			ix := index.New()
			const retry = 20 * time.Millisecond
			g := New(c, ix, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Retry: retry})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			k := index.Kind{ID: "aws.example.org/buckets", Group: "aws.example.org", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged}
			ix.SetKind(k)
			g.start(ctx, "buckets.aws.example.org", k, "/apis/aws.example.org/v1/buckets", "", "")
			wait(t, "the kind to be reported as failing", func() bool { return ix.Status().Kinds["failed"] == 1 })
			// As in the outage above: doubling from 20ms allows 5 attempts.
			time.Sleep(30 * retry)
			if n := hits.Load(); n > 8 {
				t.Errorf("%d lists in %v: a list that breaks is asked for again without a pause", n, 30*retry)
			}
		})
	}
}

// Resources that come and go leave nothing behind: the label values only
// they had are forgotten with them, not kept for as long as the process runs.
func TestStringsOfDeletedObjectsAreForgotten(t *testing.T) {
	ix := index.New()
	g := New(nil, ix, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	k := index.Kind{ID: "aws.example.org/buckets", Group: "aws.example.org", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged}
	ix.SetKind(k)
	sink := &kindSink{g: g, ctx: context.Background(), kind: k}
	obj := func(i int) *slim {
		var s slim
		s.APIVersion, s.Kind = "aws.example.org/v1", "Bucket"
		s.Metadata.Name, s.Metadata.UID = fmt.Sprint("b", i), fmt.Sprint("u", i)
		s.Metadata.Labels = map[string]string{"crossplane.io/claim-name": fmt.Sprint("claim-", i)}
		return &s
	}
	const n, stay = 3 * minSweep, 10
	for i := 0; i < n; i++ {
		sink.upsert(obj(i))
	}
	for i := stay; i < n; i++ {
		sink.remove(obj(i))
	}
	if got := g.in.Len(); got < n {
		t.Fatalf("%d strings held for %d objects, before any sweep", got, n)
	}
	g.sweepOnce()
	// Each object that stays has one string of its own; the kind, the
	// version and the label's key are shared.
	if got := g.in.Len(); got > stay+10 {
		t.Errorf("%d strings held for the %d objects that are left", got, stay)
	}
	// What is left is still what new objects share.
	a, _ := ix.Get("u0")
	sink.upsert(obj(n))
	b, _ := ix.Get(fmt.Sprint("u", n))
	if unsafe.StringData(a.Kind) != unsafe.StringData(b.Kind) {
		t.Error("an object read after the sweep does not share its kind's name with one read before")
	}
}

// A watch that ends as soon as it starts is paced like a failure, however it
// ends: closed without a word, refused as expired, or with an ERROR event.
// The first is resumed and the other two list the whole kind again, and none
// of them may be done without a pause for as long as it goes on. A watch that
// ends after it has lived a while is the API server's routine, and is
// resumed at once.
func TestWatchThatEndsAtOnceIsPaced(t *testing.T) {
	const retry = 20 * time.Millisecond
	follow := func(t *testing.T, watch http.HandlerFunc) (lists, watches *atomic.Int32) {
		lists, watches = new(atomic.Int32), new(atomic.Int32)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch q := r.URL.Query(); {
			case q.Get("sendInitialEvents") == "true":
				http.Error(w, `{"message":"sendInitialEvents is not supported"}`, http.StatusBadRequest)
			case q.Get("watch") == "true":
				watches.Add(1)
				watch(w, r)
			default:
				lists.Add(1)
				fmt.Fprint(w, `{"metadata":{"resourceVersion":"10"},"items":[]}`)
			}
		}))
		t.Cleanup(srv.Close)
		c, err := kube.New(&rest.Config{Host: srv.URL}, kube.Options{})
		if err != nil {
			t.Fatal(err)
		}
		ix := index.New()
		g := New(c, ix, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{Retry: retry})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		k := index.Kind{ID: "aws.example.org/buckets", Group: "aws.example.org", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged}
		ix.SetKind(k)
		g.start(ctx, "buckets.aws.example.org", k, "/apis/aws.example.org/v1/buckets", "", "")
		wait(t, "the first watch", func() bool { return watches.Load() > 0 })
		return lists, watches
	}
	for name, watch := range map[string]http.HandlerFunc{
		"closed at once": func(w http.ResponseWriter, r *http.Request) {},
		"expired": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"message":"too old resource version"}`, http.StatusGone)
		},
		"error event": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"type":"ERROR","object":{"code":410,"message":"too old resource version"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			lists, watches := follow(t, watch)
			// Doubling from 20ms allows 5 attempts in 30 times that.
			time.Sleep(30 * retry)
			if l, w := lists.Load(), watches.Load(); l > 8 || w > 8 {
				t.Errorf("%d lists and %d watches in %v: a watch that ends at once is taken up again without a pause", l, w, 30*retry)
			}
		})
	}
	t.Run("closed after a while", func(t *testing.T) {
		const lives = 8 * retry
		_, watches := follow(t, func(w http.ResponseWriter, r *http.Request) {
			w.(http.Flusher).Flush()
			select {
			case <-time.After(lives):
			case <-r.Context().Done():
			}
		})
		// Ten lifetimes hold ten watches when each is resumed at once. A
		// pause that grew with each would leave room for half of them.
		time.Sleep(10 * lives)
		if w := watches.Load(); w < 8 {
			t.Errorf("%d watches in ten lifetimes of one: a watch the server closed in its own time is not resumed at once", w)
		}
	})
}
