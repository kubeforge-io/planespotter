package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kubeforge-io/planespotter/hack/internal/stub"
)

// counter counts what the process asks of the API server.
type counter struct {
	lists, watches, others, bytes atomic.Int64
}

type countingTransport struct {
	next http.RoundTripper
	c    *counter
}

type countingBody struct {
	io.ReadCloser
	c *counter
}

func (b countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.c.bytes.Add(int64(n))
	return n, err
}

func (t countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	q := r.URL.Query()
	switch {
	case q.Get("watch") == "true" || q.Get("watch") == "1":
		t.c.watches.Add(1)
	case r.Method == http.MethodGet:
		t.c.lists.Add(1)
	default:
		t.c.others.Add(1)
	}
	resp, err := t.next.RoundTrip(r)
	if err == nil {
		resp.Body = countingBody{resp.Body, t.c}
	}
	return resp, err
}

// loadConfig returns a client config that counts requests and does not
// throttle: the benchmark measures what a strategy costs when unconstrained.
func loadConfig(kubeconfig string) (*rest.Config, *counter, error) {
	if kubeconfig == "" {
		kubeconfig = os.Getenv("KUBECONFIG")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, nil, err
	}
	c := &counter{}
	cfg.QPS = -1
	cfg.WarningHandler = rest.NoWarnings{}
	cfg.Wrap(func(rt http.RoundTripper) http.RoundTripper { return countingTransport{rt, c} })
	return cfg, c, nil
}

// target is one resource to ingest.
type target struct {
	GVR        schema.GroupVersionResource
	Kind       string
	Namespaced bool
	Selector   string
}

func (t target) apiVersion() string {
	if t.GVR.Group == "" {
		return t.GVR.Version
	}
	return t.GVR.Group + "/" + t.GVR.Version
}

// path is the collection URL across all namespaces.
func (t target) path() string {
	if t.GVR.Group == "" {
		return "/api/" + t.GVR.Version + "/" + t.GVR.Resource
	}
	return "/apis/" + t.GVR.Group + "/" + t.GVR.Version + "/" + t.GVR.Resource
}

const compositeSelector = "crossplane.io/composite"

// discover selects what Planespotter would watch: every CRD in the managed,
// composite or claim category, plus ConfigMaps that carry the composite label
// as the stand-in for composed non-Crossplane kinds.
func discover(ctx context.Context, dyn dynamic.Interface) ([]target, error) {
	crds, err := dyn.Resource(stub.CRDGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var out []target
	for _, crd := range crds.Items {
		cats, _, _ := unstructured.NestedStringSlice(crd.Object, "spec", "names", "categories")
		wanted := false
		for _, c := range cats {
			if c == "managed" || c == "composite" || c == "claim" {
				wanted = true
			}
		}
		if !wanted {
			continue
		}
		group, _, _ := unstructured.NestedString(crd.Object, "spec", "group")
		plural, _, _ := unstructured.NestedString(crd.Object, "spec", "names", "plural")
		kind, _, _ := unstructured.NestedString(crd.Object, "spec", "names", "kind")
		scope, _, _ := unstructured.NestedString(crd.Object, "spec", "scope")
		versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
		for _, v := range versions {
			m, _ := v.(map[string]any)
			if m["storage"] == true {
				out = append(out, target{GVR: schema.GroupVersionResource{Group: group, Version: m["name"].(string), Resource: plural},
					Kind: kind, Namespaced: scope == "Namespaced"})
			}
		}
	}
	out = append(out, target{GVR: schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, Kind: "ConfigMap",
		Namespaced: true, Selector: compositeSelector})
	return out, nil
}

// mem is a memory and CPU reading for this process.
type mem struct {
	HeapLiveMiB  float64 `json:"heap_live_mib"`
	HeapSysMiB   float64 `json:"heap_sys_mib"`
	RSSMiB       float64 `json:"rss_mib"`
	PeakRSSMiB   float64 `json:"peak_rss_mib"`
	TotalAllocMB float64 `json:"total_alloc_mib"`
	CPUSeconds   float64 `json:"cpu_seconds"`
	Goroutines   int     `json:"goroutines"`
}

// readMem forces a collection and reads memory, so HeapLive is live data.
func readMem() mem {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m := mem{
		HeapLiveMiB: mib(ms.HeapAlloc), HeapSysMiB: mib(ms.HeapSys), TotalAllocMB: mib(ms.TotalAlloc),
		CPUSeconds: cpuSeconds(), Goroutines: runtime.NumGoroutine(),
	}
	if b, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			kb, _ := strconv.ParseFloat(f[1], 64)
			switch f[0] {
			case "VmRSS:":
				m.RSSMiB = round(kb / 1024)
			case "VmHWM:":
				m.PeakRSSMiB = round(kb / 1024)
			}
		}
	}
	return m
}

func cpuSeconds() float64 {
	var ru syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return round(float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6)
}

func mib(b uint64) float64 { return round(float64(b) / (1 << 20)) }

func round(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }

// lat collects durations and reports percentiles.
type lat struct {
	mu sync.Mutex
	d  []time.Duration
}

func (l *lat) add(d time.Duration) {
	l.mu.Lock()
	l.d = append(l.d, d)
	l.mu.Unlock()
}

type percentiles struct {
	N      int     `json:"n"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	P99Ms  float64 `json:"p99_ms"`
	MaxMs  float64 `json:"max_ms"`
	MeanMs float64 `json:"mean_ms"`
}

func (l *lat) report() percentiles {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.d) == 0 {
		return percentiles{}
	}
	sort.Slice(l.d, func(i, j int) bool { return l.d[i] < l.d[j] })
	ms := func(d time.Duration) float64 { return float64(int64(float64(d)/1e3+0.5)) / 1e3 }
	at := func(p float64) float64 { return ms(l.d[min(len(l.d)-1, int(p*float64(len(l.d))))]) }
	var sum time.Duration
	for _, d := range l.d {
		sum += d
	}
	return percentiles{N: len(l.d), P50Ms: at(0.50), P95Ms: at(0.95), P99Ms: at(0.99), MaxMs: ms(l.d[len(l.d)-1]),
		MeanMs: ms(sum / time.Duration(len(l.d)))}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}
