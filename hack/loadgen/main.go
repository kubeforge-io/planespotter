// Command loadgen fills a cluster with Crossplane-shaped objects for the
// Planespotter benchmark harness and demo environment.
//
//	loadgen install   register the stub provider's CRDs
//	loadgen generate  create composite trees up to a target object count
//	loadgen churn     flip conditions on existing objects at a fixed rate
//
// It needs no Crossplane and no provider controller: it writes spec and
// status itself. See hack/README.md.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kubeforge-io/planespotter/hack/internal/stub"
)

const fieldManager = "provider-stub"

var (
	nsGVR = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	cmGVR = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: loadgen install|generate|churn [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "install":
		err = runInstall(os.Args[2:])
	case "generate":
		err = runGenerate(os.Args[2:])
	case "churn":
		err = runChurn(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(1)
	}
}

type common struct {
	kubeconfig string
	mrKinds    int
	seed       int64
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.kubeconfig, "kubeconfig", os.Getenv("KUBECONFIG"), "path to the kubeconfig")
	fs.IntVar(&c.mrKinds, "mr-kinds", 300, "managed resource kinds the stub provider registers")
	fs.Int64Var(&c.seed, "seed", 1, "random seed; the same seed gives the same cluster")
}

func (c *common) client() (dynamic.Interface, error) {
	cfg, err := clientcmd.BuildConfigFromFlags("", c.kubeconfig)
	if err != nil {
		return nil, err
	}
	cfg.QPS = -1 // loadgen is the load; it does not throttle itself
	cfg.WarningHandler = rest.NoWarnings{}
	return dynamic.NewForConfig(cfg)
}

// ---- install ----

func runInstall(args []string) error {
	var c common
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	c.register(fs)
	fs.Parse(args)
	dyn, err := c.client()
	if err != nil {
		return err
	}
	ctx := context.Background()
	kinds := stub.NewCatalog(c.mrKinds).All()
	start := time.Now()
	crds := dyn.Resource(stub.CRDGVR)
	if err := parallel(8, len(kinds), func(i int) error {
		_, err := crds.Create(ctx, kinds[i].CRD(), metav1.CreateOptions{FieldManager: fieldManager})
		if apierrors.IsAlreadyExists(err) {
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	if err := parallel(8, len(kinds), func(i int) error {
		for {
			crd, err := crds.Get(ctx, kinds[i].CRDName(), metav1.GetOptions{})
			if err != nil {
				return err
			}
			conds, _, _ := unstructured.NestedSlice(crd.Object, "status", "conditions")
			for _, c := range conds {
				m, _ := c.(map[string]any)
				if m["type"] == "Established" && m["status"] == "True" {
					return nil
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
	}); err != nil {
		return err
	}
	fmt.Printf("installed %d CRDs in %s\n", len(kinds), time.Since(start).Round(time.Millisecond))
	return nil
}

// ---- generate ----

type genOpts struct {
	common
	objects       int
	namespaces    int
	fanMin        int
	fanMax        int
	legacyShare   float64
	nestedShare   float64
	bigTrees      int
	cmShare       float64
	noiseCMs      int
	activeMRKinds int
	workers       int
	payloadScale  float64
	indexOut      string
	unhealthyXRs  float64
}

// node is one planned object.
type node struct {
	kind     stub.Kind
	isCM     bool
	ns, name string
	health   stub.Health
	errClass int
	children []*node
	claim    *node
	xr       *node // set on a claim: the composite it is bound to
	owner    *node
	uid      types.UID
}

func (n *node) gvr() schema.GroupVersionResource {
	if n.isCM {
		return cmGVR
	}
	return n.kind.GVR()
}

type planner struct {
	o     genOpts
	r     *rand.Rand
	cat   stub.Catalog
	cmrs  []stub.Kind
	nmrs  []stub.Kind
	seq   int
	count int
}

func (p *planner) nextName(prefix string) string {
	p.seq++
	return fmt.Sprintf("%s-%06d", prefix, p.seq)
}

// leaf plans one composed resource under xr. unhealthy is the chance that it
// is not healthy; two thirds of unhealthy leaves are sync errors.
func (p *planner) leaf(xr *node, unhealthy float64, errClass int) *node {
	n := &node{owner: xr, ns: xr.ns, errClass: errClass}
	switch {
	case xr.kind.Legacy:
		n.kind = p.cmrs[p.r.Intn(len(p.cmrs))]
		n.ns = ""
	case p.r.Float64() < p.o.cmShare:
		n.isCM = true
	default:
		n.kind = p.nmrs[p.r.Intn(len(p.nmrs))]
	}
	n.name = fmt.Sprintf("%s-%s", xr.name, strings.ToLower(stub.UUID(p.r)[:5]))
	if !n.isCM && p.r.Float64() < unhealthy {
		n.health = stub.SyncError
		if p.r.Intn(3) == 0 {
			n.health = stub.NotReady
		}
	}
	p.count++
	return n
}

// xr plans one composite with fan leaves. A fraction of composites are
// entirely healthy and the rest carry correlated failures of one error class,
// which is what real incidents look like and gives the overall mix of roughly
// 70% Ready, 20% Synced=False and 10% Ready=False.
func (p *planner) xr(kind stub.Kind, ns string, fan int, owner *node) *node {
	n := &node{kind: kind, ns: ns, owner: owner, name: p.nextName(strings.ToLower(kind.Kind))}
	p.count++
	unhealthy := 0.0
	if p.r.Float64() < p.o.unhealthyXRs {
		unhealthy = 0.3 / p.o.unhealthyXRs
	}
	errClass := p.r.Intn(stub.ErrorClasses)
	for i := 0; i < fan; i++ {
		n.children = append(n.children, p.leaf(n, unhealthy, errClass))
	}
	return n
}

func (p *planner) fan() int { return p.o.fanMin + p.r.Intn(p.o.fanMax-p.o.fanMin+1) }

func (p *planner) namespace() string { return fmt.Sprintf("team-%02d", p.r.Intn(p.o.namespaces)) }

func (p *planner) plan() []*node {
	var roots []*node
	// Big trees first: a root with 50 child composites of 39 leaves each is
	// 2,001 nodes, the size the tree-view budget is stated for.
	for i := 0; i < p.o.bigTrees; i++ {
		root := &node{kind: p.cat.Parent, ns: p.namespace(), name: p.nextName("xenvironment-big")}
		p.count++
		for j := 0; j < 50; j++ {
			root.children = append(root.children, p.xr(p.cat.XRs[j%len(p.cat.XRs)], root.ns, 39, root))
		}
		roots = append(roots, root)
	}
	for p.count < p.o.objects {
		switch x := p.r.Float64(); {
		case x < p.o.legacyShare:
			i := p.r.Intn(len(p.cat.LegacyXRs))
			n := p.xr(p.cat.LegacyXRs[i], "", p.fan(), nil)
			n.claim = &node{kind: p.cat.Claims[i], xr: n, ns: p.namespace(), name: p.nextName(strings.ToLower(p.cat.Claims[i].Kind))}
			p.count++
			roots = append(roots, n)
		case x < p.o.legacyShare+p.o.nestedShare:
			root := &node{kind: p.cat.Parent, ns: p.namespace(), name: p.nextName("xenvironment")}
			p.count++
			for j := 0; j < 2+p.r.Intn(3); j++ {
				root.children = append(root.children, p.xr(p.cat.XRs[p.r.Intn(len(p.cat.XRs))], root.ns, p.fan(), root))
			}
			roots = append(roots, root)
		default:
			roots = append(roots, p.xr(p.cat.XRs[p.r.Intn(len(p.cat.XRs))], p.namespace(), p.fan(), nil))
		}
	}
	return roots
}

// rollup sets each composite's health from its children, as Crossplane would.
func rollup(n *node) stub.Health {
	if len(n.children) == 0 {
		return n.health
	}
	n.health = stub.Healthy
	for _, c := range n.children {
		if rollup(c) != stub.Healthy {
			n.health = stub.NotReady
		}
	}
	if n.claim != nil {
		n.claim.health = n.health
	}
	return n.health
}

type generator struct {
	o       genOpts
	dyn     dynamic.Interface
	created atomic.Int64
	bytes   atomic.Int64
	index   chan indexEntry
}

// indexEntry is one line of the index file that churn reads.
type indexEntry struct {
	Group     string `json:"group"`
	Resource  string `json:"resource"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Leaf      bool   `json:"leaf"`
	Healthy   bool   `json:"healthy"`
}

func ref(n *node) map[string]any {
	m := map[string]any{"apiVersion": n.kind.APIVersion(), "kind": n.kind.Kind, "name": n.name}
	if n.isCM {
		m["apiVersion"], m["kind"] = "v1", "ConfigMap"
	}
	if n.ns != "" {
		m["namespace"] = n.ns
	}
	return m
}

func (g *generator) object(r *rand.Rand, n *node) *unstructured.Unstructured {
	labels := map[string]any{
		"env":  []string{"prod", "prod", "staging", "dev"}[r.Intn(4)],
		"team": fmt.Sprintf("team-%02d", r.Intn(g.o.namespaces)),
	}
	meta := map[string]any{"name": n.name, "labels": labels}
	if n.ns != "" {
		meta["namespace"] = n.ns
	}
	if o := n.owner; o != nil {
		labels[stub.LabelComposite] = o.name
		meta["ownerReferences"] = []any{map[string]any{
			"apiVersion": o.kind.APIVersion(), "kind": o.kind.Kind, "name": o.name, "uid": string(o.uid),
			"controller": true, "blockOwnerDeletion": true,
		}}
	}
	if n.isCM {
		meta["annotations"] = map[string]any{stub.AnnResource: "config"}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta,
			"data": map[string]any{"endpoint": "https://" + n.name + ".example.internal", "region": "eu-west-1"},
		}}
	}
	obj := map[string]any{"apiVersion": n.kind.APIVersion(), "kind": n.kind.Kind, "metadata": meta}
	composition := map[string]any{"name": strings.ToLower(n.kind.Kind) + "-default"}
	revision := map[string]any{"name": fmt.Sprintf("%s-default-%07x", strings.ToLower(n.kind.Kind), 0xabc0000+r.Intn(3))}
	switch n.kind.Role {
	case stub.RoleMR:
		meta["annotations"] = map[string]any{stub.AnnExternal: n.name + "-" + stub.UUID(r)[:8], stub.AnnResource: "resource-" + fmt.Sprint(r.Intn(40))}
		meta["finalizers"] = []any{"finalizer.managedresource.crossplane.io"}
		obj["spec"] = map[string]any{
			"forProvider":        stub.Payload(r, int(float64(stub.MRSize(r))*g.o.payloadScale/3)),
			"providerConfigRef":  map[string]any{"name": "default", "kind": "ClusterProviderConfig"},
			"managementPolicies": []any{"*"},
			"deletionPolicy":     "Delete",
		}
	case stub.RoleClaim:
		obj["spec"] = map[string]any{
			"parameters":     stub.Payload(r, 600),
			"compositionRef": composition,
			"resourceRef":    ref(n.xr),
		}
	case stub.RoleXR:
		var refs []any
		for _, c := range n.children {
			refs = append(refs, ref(c))
		}
		spec := map[string]any{"parameters": stub.Payload(r, 600)}
		if n.kind.Legacy {
			meta["labels"].(map[string]any)[stub.LabelClaimName] = n.claim.name
			meta["labels"].(map[string]any)[stub.LabelClaimNS] = n.claim.ns
			spec["resourceRefs"] = refs
			spec["compositionRef"] = composition
			spec["compositionRevisionRef"] = revision
			spec["compositionUpdatePolicy"] = "Automatic"
			spec["claimRef"] = ref(n.claim)
		} else {
			spec["crossplane"] = map[string]any{
				"resourceRefs":            refs,
				"compositionRef":          composition,
				"compositionRevisionRef":  revision,
				"compositionUpdatePolicy": "Automatic",
			}
		}
		obj["spec"] = spec
	}
	return &unstructured.Unstructured{Object: obj}
}

func status(r *rand.Rand, n *node, spec map[string]any, stamp bool) map[string]any {
	now := time.Now()
	st := map[string]any{"conditions": stub.Conditions(r, n.health, n.errClass, now)}
	if n.kind.Role == stub.RoleMR && spec != nil {
		// atProvider mirrors forProvider and adds computed fields, as upjet does.
		at := map[string]any{}
		if fp, ok := spec["forProvider"].(map[string]any); ok {
			for k, v := range fp {
				at[k] = v
			}
			for k, v := range stub.Payload(r, approx(fp)/3) {
				at["computed_"+k] = v
			}
		}
		at["id"] = stub.UUID(r)
		st["atProvider"] = at
		st["observedGeneration"] = int64(1)
	}
	if stamp {
		st["loadgenStamp"] = now.UnixNano()
	}
	return st
}

func approx(m map[string]any) int {
	b, _ := json.Marshal(m)
	return len(b)
}

func (g *generator) create(ctx context.Context, r *rand.Rand, n *node) error {
	obj := g.object(r, n)
	res := g.dyn.Resource(n.gvr())
	var ri dynamic.ResourceInterface = res
	if n.ns != "" {
		ri = res.Namespace(n.ns)
	}
	out, err := ri.Create(ctx, obj, metav1.CreateOptions{FieldManager: fieldManager})
	if err != nil {
		return fmt.Errorf("create %s %s/%s: %w", n.gvr().Resource, n.ns, n.name, err)
	}
	n.uid = out.GetUID()
	size := approx(obj.Object)
	if !n.isCM {
		spec, _ := obj.Object["spec"].(map[string]any)
		patch, _ := json.Marshal(map[string]any{"status": status(r, n, spec, false)})
		if _, err := ri.Patch(ctx, n.name, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: fieldManager}, "status"); err != nil {
			return fmt.Errorf("status %s %s/%s: %w", n.gvr().Resource, n.ns, n.name, err)
		}
		size += len(patch)
	}
	g.created.Add(1)
	g.bytes.Add(int64(size))
	g.index <- indexEntry{Group: n.gvr().Group, Resource: n.gvr().Resource, Namespace: n.ns, Name: n.name,
		Leaf: len(n.children) == 0 && n.kind.Role == stub.RoleMR, Healthy: n.health == stub.Healthy}
	return nil
}

// tree creates a composite, then everything below it. Parents go first
// because children carry the parent's UID in their owner reference.
func (g *generator) tree(ctx context.Context, r *rand.Rand, n *node) error {
	if n.claim != nil {
		if err := g.create(ctx, r, n.claim); err != nil {
			return err
		}
	}
	if err := g.create(ctx, r, n); err != nil {
		return err
	}
	for _, c := range n.children {
		if err := g.tree(ctx, r, c); err != nil {
			return err
		}
	}
	return nil
}

func runGenerate(args []string) error {
	var o genOpts
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	o.register(fs)
	fs.IntVar(&o.objects, "objects", 50000, "target number of objects (composites, claims and composed resources)")
	fs.IntVar(&o.namespaces, "namespaces", 20, "number of team namespaces")
	fs.IntVar(&o.fanMin, "fanout-min", 8, "minimum composed resources per composite")
	fs.IntVar(&o.fanMax, "fanout-max", 40, "maximum composed resources per composite")
	fs.Float64Var(&o.legacyShare, "legacy-share", 0.2, "share of composites that are v1-style LegacyCluster XRs with a claim")
	fs.Float64Var(&o.nestedShare, "nested-share", 0.03, "share of roots that are composites of composites")
	fs.IntVar(&o.bigTrees, "big-trees", 2, "number of 2,001-node trees to create")
	fs.Float64Var(&o.cmShare, "configmap-share", 0.03, "share of composed resources that are labelled ConfigMaps")
	fs.IntVar(&o.noiseCMs, "noise-configmaps", 2000, "unlabelled ConfigMaps that Planespotter must not cache")
	fs.IntVar(&o.activeMRKinds, "active-mr-kinds", 60, "managed resource kinds that get objects; the rest stay empty")
	fs.IntVar(&o.workers, "workers", 32, "concurrent tree writers")
	fs.Float64Var(&o.payloadScale, "payload-scale", 1, "scale managed resource payloads; 1 gives 10-50 KB objects")
	fs.Float64Var(&o.unhealthyXRs, "unhealthy-xr-share", 0.4, "share of composites that carry failures")
	fs.StringVar(&o.indexOut, "index-out", "loadgen-index.jsonl", "file listing what was created, read by churn")
	fs.Parse(args)

	dyn, err := o.client()
	if err != nil {
		return err
	}
	ctx := context.Background()
	cat := stub.NewCatalog(o.mrKinds)
	p := &planner{o: o, r: rand.New(rand.NewSource(o.seed)), cat: cat}
	half := o.activeMRKinds / 2
	p.cmrs = cat.ClusterMRs[:min(half, len(cat.ClusterMRs))]
	p.nmrs = cat.NamespacedMRs[:min(o.activeMRKinds-half, len(cat.NamespacedMRs))]
	roots := p.plan()
	for _, n := range roots {
		rollup(n)
	}
	fmt.Printf("planned %d objects in %d trees\n", p.count, len(roots))

	for i := 0; i < o.namespaces; i++ {
		ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace",
			"metadata": map[string]any{"name": fmt.Sprintf("team-%02d", i)}}}
		if _, err := dyn.Resource(nsGVR).Create(ctx, ns, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}

	f, err := os.Create(o.indexOut)
	if err != nil {
		return err
	}
	defer f.Close()
	g := &generator{o: o, dyn: dyn, index: make(chan indexEntry, 1024)}
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		w := bufio.NewWriter(f)
		enc := json.NewEncoder(w)
		for e := range g.index {
			enc.Encode(e)
		}
		w.Flush()
	}()

	start := time.Now()
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fmt.Printf("  %d/%d objects, %d MiB written\n", g.created.Load(), p.count, g.bytes.Load()>>20)
			}
		}
	}()
	err = parallel(o.workers, len(roots), func(i int) error {
		return g.tree(ctx, rand.New(rand.NewSource(o.seed+int64(i)+1)), roots[i])
	})
	if err == nil {
		err = parallel(o.workers, o.noiseCMs, func(i int) error {
			cm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
				"metadata": map[string]any{"name": fmt.Sprintf("noise-%05d", i), "namespace": fmt.Sprintf("team-%02d", i%o.namespaces)},
				"data":     map[string]any{"unrelated": "true"}}}
			_, err := dyn.Resource(cmGVR).Namespace(cm.GetNamespace()).Create(ctx, cm, metav1.CreateOptions{})
			return err
		})
	}
	close(done)
	close(g.index)
	writer.Wait()
	if err != nil {
		return err
	}
	el := time.Since(start)
	fmt.Printf("created %d objects (%d MiB) in %s, %.0f objects/s\n", g.created.Load(), g.bytes.Load()>>20,
		el.Round(time.Second), float64(g.created.Load())/el.Seconds())
	return nil
}

// ---- churn ----

func runChurn(args []string) error {
	var c common
	fs := flag.NewFlagSet("churn", flag.ExitOnError)
	c.register(fs)
	index := fs.String("index", "loadgen-index.jsonl", "index file written by generate")
	rate := fs.Float64("rate", 0, "condition changes per second; 0 derives it from -percent-per-minute")
	percent := fs.Float64("percent-per-minute", 1, "share of leaf objects to change per minute")
	duration := fs.Duration("duration", time.Minute, "how long to churn")
	workers := fs.Int("workers", 32, "concurrent writers")
	fs.Parse(args)

	dyn, err := c.client()
	if err != nil {
		return err
	}
	f, err := os.Open(*index)
	if err != nil {
		return err
	}
	defer f.Close()
	var leaves []indexEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e indexEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return err
		}
		if e.Leaf {
			leaves = append(leaves, e)
		}
	}
	if len(leaves) == 0 {
		return fmt.Errorf("no leaf objects in %s", *index)
	}
	if *rate == 0 {
		*rate = float64(len(leaves)) * *percent / 100 / 60
	}
	fmt.Printf("churning %d leaves at %.1f changes/s for %s\n", len(leaves), *rate, *duration)

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	work := make(chan int, *workers*4)
	var sent, failed, late atomic.Int64
	var mu sync.Mutex
	var rt []time.Duration
	var wg sync.WaitGroup
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			r := rand.New(rand.NewSource(c.seed + int64(w)))
			for i := range work {
				e := &leaves[i]
				n := &node{kind: stub.Kind{Role: stub.RoleMR}, errClass: r.Intn(stub.ErrorClasses)}
				if e.Healthy {
					n.health = stub.SyncError
				}
				patch, _ := json.Marshal(map[string]any{"status": status(r, n, nil, true)})
				res := dyn.Resource(schema.GroupVersionResource{Group: e.Group, Version: stub.Version, Resource: e.Resource})
				var ri dynamic.ResourceInterface = res
				if e.Namespace != "" {
					ri = res.Namespace(e.Namespace)
				}
				begin := time.Now()
				if _, err := ri.Patch(context.Background(), e.Name, types.MergePatchType, patch, metav1.PatchOptions{FieldManager: fieldManager}, "status"); err != nil {
					failed.Add(1)
					continue
				}
				mu.Lock()
				rt = append(rt, time.Since(begin))
				mu.Unlock()
				e.Healthy = !e.Healthy
				sent.Add(1)
			}
		}(w)
	}
	// Each leaf is handed to one worker at a time, so Healthy is not raced.
	r := rand.New(rand.NewSource(c.seed))
	busy := make(map[int]time.Time)
	interval := time.Duration(float64(time.Second) / *rate)
	next := time.Now()
loop:
	for {
		if d := time.Until(next); d > 0 {
			select {
			case <-ctx.Done():
				break loop
			case <-time.After(d):
			}
		} else if ctx.Err() != nil {
			break
		}
		next = next.Add(interval)
		i := r.Intn(len(leaves))
		if t, ok := busy[i]; ok && time.Since(t) < 5*time.Second {
			continue
		}
		busy[i] = time.Now()
		select {
		case work <- i:
		default:
			late.Add(1) // writers are saturated; the API server cannot keep up
		}
	}
	close(work)
	wg.Wait()
	fmt.Printf("sent %d changes (%.1f/s), %d failed, %d dropped\n", sent.Load(), float64(sent.Load())/duration.Seconds(), failed.Load(), late.Load())
	if len(rt) > 0 {
		// The write's own round trip is part of any write-to-screen latency
		// measured from loadgen's stamp, so report it.
		sort.Slice(rt, func(i, j int) bool { return rt[i] < rt[j] })
		at := func(p float64) time.Duration {
			return rt[min(len(rt)-1, int(p*float64(len(rt))))].Round(time.Millisecond)
		}
		fmt.Printf("write round trip: p50 %s, p95 %s, p99 %s\n", at(0.5), at(0.95), at(0.99))
	}
	return nil
}

// parallel runs fn(0..n-1) on up to workers goroutines and returns the first error.
func parallel(workers, n int, fn func(i int) error) error {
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
