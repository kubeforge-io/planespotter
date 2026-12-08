package main

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"

	"github.com/kubeforge-io/planespotter/hack/internal/project"
)

// ingestResult is what one ingestion run reports.
type ingestResult struct {
	Strategy   string  `json:"strategy"`
	WatchList  bool    `json:"watch_list_requested"`
	Parallel   int     `json:"parallel"`
	Kinds      int     `json:"kinds"`
	Objects    int     `json:"objects"`
	SyncMs     int64   `json:"sync_ms"`
	Lists      int64   `json:"list_requests"`
	Watches    int64   `json:"watch_requests"`
	ReadMiB    float64 `json:"bytes_read_mib"`
	Throttled  int64   `json:"responses_429"`
	Reconnects int64   `json:"watch_reconnects"`
	AfterSync  mem     `json:"after_sync"`
	PerObjectB float64 `json:"heap_bytes_per_object"`
	// Churn is set when -latency is used: the time from loadgen's write to
	// the change being applied to the in-process index.
	Churn *churnResult `json:"churn,omitempty"`
}

type churnResult struct {
	Seconds      float64     `json:"seconds"`
	Events       int64       `json:"events"`
	EventsPerSec float64     `json:"events_per_sec"`
	CPUSeconds   float64     `json:"cpu_seconds"`
	Latency      percentiles `json:"write_to_index"`
}

// ingester is one way of getting every target into process memory.
type ingester struct {
	cfg      *rest.Config
	dyn      dynamic.Interface
	targets  []target
	parallel int
	pageSize int
	ix       *project.Index
	events   atomic.Int64
	// throttled counts 429 responses that were waited out.
	throttled atomic.Int64
	// reconnects counts watch streams that ended and were reopened.
	reconnects atomic.Int64
	lat        lat
	since      atomic.Int64 // only stamps after this unix-nano time are measured
	count      func() int
}

func (g *ingester) observe(o *project.Obj) {
	g.events.Add(1)
	if s := g.since.Load(); s > 0 && o.Stamp > s {
		g.lat.add(time.Duration(time.Now().UnixNano() - o.Stamp))
	}
}

func runIngest(args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ExitOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to the kubeconfig")
	strategy := fs.String("strategy", "slim", "informer-full | informer-strip | reflector-project | slim")
	watchList := fs.Bool("watch-list", false, "slim only: sync with a streaming list (sendInitialEvents) instead of paged LIST. "+
		"The client-go strategies take this from KUBE_FEATURE_WatchListClient.")
	par := fs.Int("parallel", 16, "kinds synced concurrently at start")
	page := fs.Int("page-size", 500, "slim only: LIST page size")
	ready := fs.String("ready-file", "", "create this file once synced, so a script can start churn at the right moment")
	latency := fs.Duration("latency", 0, "after sync, measure write-to-index latency for this long (run loadgen churn meanwhile)")
	dump := fs.String("dump", "", "write the projections to this file for the graph, query and store experiments")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)

	cfg, cnt, err := loadConfig(*kubeconfig)
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	targets, err := discover(ctx, dyn)
	if err != nil {
		return err
	}
	// Discovery is not part of what is being compared.
	cnt.lists.Store(0)
	cnt.bytes.Store(0)

	g := &ingester{cfg: cfg, dyn: dyn, targets: targets, parallel: *par, pageSize: *page, ix: project.NewIndex()}
	g.count = g.ix.Len
	start := time.Now()
	switch *strategy {
	case "informer-full":
		err = g.informers(ctx, false)
	case "informer-strip":
		err = g.informers(ctx, true)
	case "reflector-project":
		err = g.reflectors(ctx)
	case "slim":
		err = g.slim(ctx, *watchList)
	default:
		err = fmt.Errorf("unknown strategy %q", *strategy)
	}
	if err != nil {
		return err
	}
	res := ingestResult{Strategy: *strategy, Parallel: *par, Kinds: len(targets), SyncMs: time.Since(start).Milliseconds()}
	res.WatchList = *watchList || (*strategy != "slim" && os.Getenv("KUBE_FEATURE_WatchListClient") == "true")
	res.Lists, res.Watches, res.ReadMiB = cnt.lists.Load(), cnt.watches.Load(), mib(uint64(cnt.bytes.Load()))
	res.Throttled, res.Reconnects = g.throttled.Load(), g.reconnects.Load()
	res.AfterSync = readMem()
	res.Objects = g.count()
	if res.Objects > 0 {
		res.PerObjectB = round(res.AfterSync.HeapLiveMiB * (1 << 20) / float64(res.Objects))
	}

	if *ready != "" {
		if err := os.WriteFile(*ready, nil, 0o644); err != nil {
			return err
		}
	}
	if *latency > 0 {
		time.Sleep(5 * time.Second) // let churn reach its rate
		cpu0, ev0 := cpuSeconds(), g.events.Load()
		g.since.Store(time.Now().UnixNano())
		fmt.Fprintf(os.Stderr, "synced; measuring churn for %s\n", *latency)
		time.Sleep(*latency)
		ev := g.events.Load() - ev0
		res.Churn = &churnResult{Seconds: latency.Seconds(), Events: ev, EventsPerSec: round(float64(ev) / latency.Seconds()),
			CPUSeconds: round(cpuSeconds() - cpu0), Latency: g.lat.report()}
		res.Reconnects = g.reconnects.Load()
	}
	if *dump != "" {
		f, err := os.Create(*dump)
		if err != nil {
			return err
		}
		if err := gob.NewEncoder(f).Encode(g.ix.All()); err != nil {
			return err
		}
		f.Close()
	}
	return emit(*out, res)
}

// ---- client-go informers: the default way, caching whole objects ----

func strip(obj any) (any, error) {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		u.SetManagedFields(nil)
		unstructured.RemoveNestedField(u.Object, "spec", "forProvider")
		unstructured.RemoveNestedField(u.Object, "status", "atProvider")
	}
	return obj, nil
}

func (g *ingester) informers(ctx context.Context, stripped bool) error {
	infs := make([]cache.SharedIndexInformer, len(g.targets))
	for i, t := range g.targets {
		sel := t.Selector
		inf := dynamicinformer.NewFilteredDynamicInformer(g.dyn, t.GVR, metav1.NamespaceAll, 0, cache.Indexers{},
			func(o *metav1.ListOptions) { o.LabelSelector = sel }).Informer()
		if stripped {
			if err := inf.SetTransform(strip); err != nil {
				return err
			}
		}
		infs[i] = inf
	}
	g.count = func() int {
		n := 0
		for _, inf := range infs {
			n += len(inf.GetStore().ListKeys())
		}
		return n
	}
	return parallelDo(g.parallel, len(infs), func(i int) error {
		go infs[i].Run(ctx.Done())
		if !cache.WaitForCacheSync(ctx.Done(), infs[i].HasSynced) {
			return fmt.Errorf("%s did not sync", g.targets[i].GVR.Resource)
		}
		return nil
	})
}

// ---- client-go reflectors feeding a projecting store ----

// projStore is a cache.Store that keeps projections instead of objects.
type projStore struct {
	g      *ingester
	synced chan struct{}
	once   sync.Once
}

func (s *projStore) put(obj any) error {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		o := project.FromUnstructured(u, s.g.ix.In)
		s.g.observe(&o)
		s.g.ix.Put(o)
	}
	return nil
}

func (s *projStore) Add(obj any) error    { return s.put(obj) }
func (s *projStore) Update(obj any) error { return s.put(obj) }
func (s *projStore) Delete(obj any) error {
	if d, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = d.Obj
	}
	if u, ok := obj.(*unstructured.Unstructured); ok {
		s.g.ix.Delete(string(u.GetUID()))
	}
	return nil
}
func (s *projStore) Replace(list []any, _ string) error {
	for _, obj := range list {
		s.put(obj)
	}
	s.once.Do(func() { close(s.synced) })
	return nil
}
func (s *projStore) Resync() error                      { return nil }
func (s *projStore) List() []any                        { return nil }
func (s *projStore) ListKeys() []string                 { return nil }
func (s *projStore) Get(any) (any, bool, error)         { return nil, false, nil }
func (s *projStore) GetByKey(string) (any, bool, error) { return nil, false, nil }

func (g *ingester) reflectors(ctx context.Context) error {
	return parallelDo(g.parallel, len(g.targets), func(i int) error {
		t := g.targets[i]
		res := g.dyn.Resource(t.GVR)
		lw := &cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
				o.LabelSelector = t.Selector
				return res.List(ctx, o)
			},
			WatchFuncWithContext: func(ctx context.Context, o metav1.ListOptions) (watch.Interface, error) {
				o.LabelSelector = t.Selector
				return res.Watch(ctx, o)
			},
		}
		store := &projStore{g: g, synced: make(chan struct{})}
		r := cache.NewReflectorWithOptions(lw, &unstructured.Unstructured{}, store, cache.ReflectorOptions{Name: t.GVR.Resource})
		go r.RunWithContext(ctx)
		select {
		case <-store.synced:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// ---- slim: raw HTTP, typed decode straight into the projection ----

type slimList struct {
	Metadata struct {
		ResourceVersion string `json:"resourceVersion"`
		Continue        string `json:"continue"`
	} `json:"metadata"`
	Items []project.Slim `json:"items"`
}

type slimEvent struct {
	Type   string       `json:"type"`
	Object project.Slim `json:"object"`
}

func (g *ingester) slim(ctx context.Context, watchList bool) error {
	hc, err := rest.HTTPClientFor(g.cfg)
	if err != nil {
		return err
	}
	return parallelDo(g.parallel, len(g.targets), func(i int) error {
		t := g.targets[i]
		synced := make(chan error, 1)
		if watchList {
			go g.slimWatch(ctx, hc, t, "", synced)
		} else {
			rv, err := g.slimList(ctx, hc, t)
			if err != nil {
				return err
			}
			go g.slimWatch(ctx, hc, t, rv, nil)
			return nil
		}
		select {
		case err := <-synced:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// get issues one request. A 429 is the API server asking for patience,
// typically while it fills its own cache after a restart, so it is retried
// after the interval the server names.
func (g *ingester) get(ctx context.Context, hc *http.Client, t target, q url.Values) (*http.Response, error) {
	if t.Selector != "" {
		q.Set("labelSelector", t.Selector)
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(g.cfg.Host, "/")+t.path()+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || attempt == 60 {
			return nil, fmt.Errorf("%s: %s", t.path(), resp.Status)
		}
		g.throttled.Add(1)
		wait := time.Second
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = time.Duration(s) * time.Second
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (g *ingester) apply(t target, s *project.Slim) {
	if s.Kind == "" { // typed lists omit kind on items
		s.Kind, s.APIVersion = t.Kind, t.apiVersion()
	}
	o := project.FromSlim(s, g.ix.In)
	g.observe(&o)
	g.ix.Put(o)
}

// slimList pages through one kind. An unset resourceVersion makes the API
// server honour the limit, so no response is larger than one page.
func (g *ingester) slimList(ctx context.Context, hc *http.Client, t target) (string, error) {
	cont := ""
	for {
		q := url.Values{"limit": {fmt.Sprint(g.pageSize)}}
		if cont != "" {
			q.Set("continue", cont)
		}
		resp, err := g.get(ctx, hc, t, q)
		if err != nil {
			return "", err
		}
		var l slimList
		err = json.NewDecoder(resp.Body).Decode(&l)
		resp.Body.Close()
		if err != nil {
			return "", err
		}
		for i := range l.Items {
			g.apply(t, &l.Items[i])
		}
		if cont = l.Metadata.Continue; cont == "" {
			return l.Metadata.ResourceVersion, nil
		}
	}
}

// slimWatch follows one kind. With rv empty it asks for a streaming list:
// the server sends the current state as ADDED events, then a bookmark.
func (g *ingester) slimWatch(ctx context.Context, hc *http.Client, t target, rv string, synced chan<- error) {
	report := func(err error) {
		if synced != nil {
			synced <- err
			synced = nil
		}
	}
	// initial is true until the streamed list has been received in full. A
	// stream that breaks before then is started over, not resumed: resuming
	// would silently miss the objects it had not sent yet.
	initial := rv == ""
	for ctx.Err() == nil {
		q := url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}}
		if initial {
			rv = ""
			q.Set("sendInitialEvents", "true")
			q.Set("resourceVersionMatch", "NotOlderThan")
		} else {
			q.Set("resourceVersion", rv)
		}
		resp, err := g.get(ctx, hc, t, q)
		if err != nil {
			report(err)
			time.Sleep(time.Second)
			continue
		}
		dec := json.NewDecoder(resp.Body)
		for {
			var ev slimEvent
			if err := dec.Decode(&ev); err != nil {
				if ctx.Err() == nil {
					g.reconnects.Add(1)
					if os.Getenv("BENCH_DEBUG") != "" {
						fmt.Fprintf(os.Stderr, "%s: watch ended: %v\n", t.path(), err)
					}
				}
				break
			}
			switch ev.Type {
			case "ADDED", "MODIFIED":
				g.apply(t, &ev.Object)
			case "DELETED":
				g.ix.Delete(ev.Object.Metadata.UID)
			case "BOOKMARK":
				if ev.Object.Metadata.Annotations["k8s.io/initial-events-end"] == "true" {
					initial = false
					report(nil)
				}
			default:
				fmt.Fprintf(os.Stderr, "%s: watch event %q at resourceVersion %q\n", t.path(), ev.Type, rv)
				report(fmt.Errorf("%s: watch event %q", t.path(), ev.Type))
			}
			if ev.Object.Metadata.ResourceVersion != "" {
				rv = ev.Object.Metadata.ResourceVersion
			}
		}
		resp.Body.Close()
	}
}

func parallelDo(workers, n int, fn func(i int) error) error {
	var (
		wg    sync.WaitGroup
		next  atomic.Int64
		once  sync.Once
		first error
		stop  atomic.Bool
	)
	next.Store(-1)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1))
				if i >= n || stop.Load() {
					return
				}
				if err := fn(i); err != nil {
					once.Do(func() { first = err })
					stop.Store(true)
					return
				}
			}
		}()
	}
	wg.Wait()
	return first
}
