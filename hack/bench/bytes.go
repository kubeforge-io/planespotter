package main

import (
	"context"
	"encoding/json"
	"flag"
	"runtime"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/kubeforge-io/planespotter/hack/internal/project"
)

type sizeDist struct {
	Mean int `json:"mean"`
	P50  int `json:"p50"`
	P95  int `json:"p95"`
	Max  int `json:"max"`
}

func dist(v []int) sizeDist {
	if len(v) == 0 {
		return sizeDist{}
	}
	sort.Ints(v)
	sum := 0
	for _, x := range v {
		sum += x
	}
	return sizeDist{Mean: sum / len(v), P50: v[len(v)/2], P95: v[len(v)*95/100], Max: v[len(v)-1]}
}

// classBytes is the size of one class of object in each form.
type classBytes struct {
	Sample int `json:"sample"`
	// JSON sizes, in bytes.
	Full            sizeDist `json:"json_full"`
	NoManagedFields sizeDist `json:"json_without_managed_fields"`
	Stripped        sizeDist `json:"json_stripped"`
	Projection      sizeDist `json:"json_projection"`
	// Go heap per object, in bytes, measured by holding the whole sample.
	HeapFull       int `json:"heap_unstructured_full"`
	HeapStripped   int `json:"heap_unstructured_stripped"`
	HeapProjection int `json:"heap_projection"`
}

func heapLive() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

func measureClass(raw [][]byte) classBytes {
	c := classBytes{Sample: len(raw)}
	if len(raw) == 0 {
		return c
	}
	var full, nomf, stripped, proj []int
	base := heapLive()
	objs := make([]*unstructured.Unstructured, len(raw))
	for i, b := range raw {
		u := &unstructured.Unstructured{}
		must(json.Unmarshal(b, &u.Object))
		objs[i] = u
		full = append(full, len(b))
	}
	c.HeapFull = int((heapLive() - base) / uint64(len(raw)))
	for _, u := range objs {
		pb, _ := json.Marshal(project.FromUnstructured(u, project.NewInterner()))
		proj = append(proj, len(pb))
		u.SetManagedFields(nil)
		b, _ := json.Marshal(u.Object)
		nomf = append(nomf, len(b))
		strip(u)
		b, _ = json.Marshal(u.Object)
		stripped = append(stripped, len(b))
	}
	// Re-decode the stripped form so its heap does not share the big maps.
	for i, u := range objs {
		b, _ := json.Marshal(u.Object)
		n := &unstructured.Unstructured{}
		must(json.Unmarshal(b, &n.Object))
		objs[i] = n
	}
	c.HeapStripped = int((heapLive() - base) / uint64(len(raw)))
	runtime.KeepAlive(objs)
	objs = nil
	in := project.NewInterner()
	projs := make([]project.Obj, len(raw))
	for i, b := range raw {
		u := &unstructured.Unstructured{}
		must(json.Unmarshal(b, &u.Object))
		projs[i] = project.FromUnstructured(u, in)
	}
	c.HeapProjection = int((heapLive() - base) / uint64(len(raw)))
	runtime.KeepAlive(projs)
	runtime.KeepAlive(in)
	c.Full, c.NoManagedFields, c.Stripped, c.Projection = dist(full), dist(nomf), dist(stripped), dist(proj)
	return c
}

// runBytes samples objects from the cluster and reports what each costs as
// JSON and on the Go heap: whole, without managedFields, without the
// provider payload, and as a projection.
func runBytes(args []string) error {
	fs := flag.NewFlagSet("bytes", flag.ExitOnError)
	kubeconfig := fs.String("kubeconfig", "", "path to the kubeconfig")
	sample := fs.Int("sample", 3000, "objects to sample per class")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)

	cfg, _, err := loadConfig(*kubeconfig)
	if err != nil {
		return err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	targets, err := discover(ctx, dyn)
	if err != nil {
		return err
	}
	var mrs, xrs [][]byte
	for _, t := range targets {
		if len(mrs) >= *sample && len(xrs) >= *sample {
			break
		}
		l, err := dyn.Resource(t.GVR).List(ctx, metav1.ListOptions{Limit: 100, LabelSelector: t.Selector})
		if err != nil {
			return err
		}
		for i := range l.Items {
			u := &l.Items[i]
			b, _ := json.Marshal(u.Object)
			if _, ok, _ := unstructured.NestedMap(u.Object, "spec", "forProvider"); ok {
				if len(mrs) < *sample {
					mrs = append(mrs, b)
				}
			} else if _, ok, _ := unstructured.NestedMap(u.Object, "spec"); ok && len(xrs) < *sample {
				xrs = append(xrs, b)
			}
		}
	}
	return emit(*out, map[string]classBytes{"managed_resources": measureClass(mrs), "composites_and_claims": measureClass(xrs)})
}
