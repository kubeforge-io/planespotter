package ingest

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// Options tune ingestion.
type Options struct {
	// SyncConcurrency is how many kinds run their first sync at once.
	SyncConcurrency int
	// PageSize is the LIST page size where streaming lists are unavailable.
	PageSize int
	// Retry is the first delay after a failed request. Zero means one second.
	Retry time.Duration
	// Sweep is how often the strings shared between objects are checked
	// for ones nothing uses any more. Zero means every ten minutes.
	Sweep time.Duration
}

// Ingester owns every watch Planespotter holds.
type Ingester struct {
	c         *kube.Client
	ix        *index.Index
	log       *slog.Logger
	opts      Options
	in        *semantics.Interner
	streaming atomic.Bool
	// slots limits concurrent first syncs.
	slots chan struct{}
	// swept is how many shared strings were left after the last sweep.
	swept int

	// refKinds holds every kind a composite has referenced; refQueue feeds
	// the ones not yet looked at to followComposed.
	refKinds   sync.Map
	refQueue   chan gvk
	discovered chan struct{}
	once       sync.Once

	mu      sync.Mutex
	workers map[string]*worker // by CRD name, or "composed:" and a kind ID
}

type worker struct {
	kind   index.Kind
	cancel context.CancelFunc
	// done is closed when the follower has returned.
	done chan struct{}
}

func New(c *kube.Client, ix *index.Index, log *slog.Logger, o Options) *Ingester {
	if o.SyncConcurrency <= 0 {
		o.SyncConcurrency = 4
	}
	if o.PageSize <= 0 {
		o.PageSize = 500
	}
	if o.Sweep <= 0 {
		o.Sweep = 10 * time.Minute
	}
	g := &Ingester{c: c, ix: ix, log: log, opts: o, in: semantics.NewInterner(), workers: map[string]*worker{},
		slots: make(chan struct{}, o.SyncConcurrency), refQueue: make(chan gvk, 4096), discovered: make(chan struct{})}
	g.streaming.Store(true)
	return g
}

// Run follows CustomResourceDefinitions and, through them, every selected
// kind. It returns when the context ends.
func (g *Ingester) Run(ctx context.Context) {
	go g.followComposed(ctx)
	go g.sweep(ctx)
	f := &follower[crd, *crd]{
		c: g.c, path: "/apis/apiextensions.k8s.io/v1/customresourcedefinitions", pageSize: 100,
		streaming: &g.streaming, sink: &crdSink{g: g, ctx: ctx}, retry: g.opts.Retry,
	}
	f.run(ctx)
}

// minSweep is the number of shared strings below which none are looked for
// that could go: a few thousand short strings are not worth a pass over
// every object.
const minSweep = 4096

// sweep forgets, from time to time, the shared strings no object has any
// more. The interner holds every label value and every error text it was
// ever given, and a cluster where resources come and go, or fail with a
// different message each time, gives it new ones for as long as it runs.
//
// A sweep reads every object, so it only happens once the strings have
// doubled since the last one: in a cluster that stands still, never.
func (g *Ingester) sweep(ctx context.Context) {
	t := time.NewTicker(g.opts.Sweep)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		g.sweepOnce()
	}
}

func (g *Ingester) sweepOnce() {
	before := g.in.Len()
	if before < minSweep || before < 2*g.swept {
		return
	}
	g.in.Sweep(func(mark func(string)) {
		g.ix.Each(func(o *semantics.Obj) { o.Interned(mark) })
	})
	g.swept = g.in.Len()
	g.log.Debug("forgot shared strings no object has any more", "before", before, "after", g.swept)
}

// ---- discovery ----

// crd is the part of a CustomResourceDefinition that discovery reads. Real
// provider CRDs carry hundreds of kilobytes of schema each; none of it is
// decoded.
type crd struct {
	Metadata struct {
		Name            string            `json:"name"`
		ResourceVersion string            `json:"resourceVersion"`
		Annotations     map[string]string `json:"annotations"`
		OwnerReferences []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec struct {
		Group string `json:"group"`
		Scope string `json:"scope"`
		Names struct {
			Kind       string   `json:"kind"`
			Plural     string   `json:"plural"`
			Categories []string `json:"categories"`
		} `json:"names"`
		Versions []struct {
			Name    string `json:"name"`
			Served  bool   `json:"served"`
			Storage bool   `json:"storage"`
		} `json:"versions"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

func (c *crd) resourceVersion() string    { return c.Metadata.ResourceVersion }
func (c *crd) annotation(k string) string { return c.Metadata.Annotations[k] }

// role decides whether a CRD is one Planespotter follows, and as what.
// Crossplane marks the kinds it generates and the kinds providers ship with
// categories, and its own APIs live under crossplane.io.
func (c *crd) role() string {
	// A provider keeps one ProviderConfigUsage per managed resource. They
	// would double the index and say nothing the managed resource does not.
	if strings.HasSuffix(c.Spec.Names.Kind, "ProviderConfigUsage") {
		return ""
	}
	// A function's package installs the schema of its input as a CRD, so
	// that a composition step can be validated. No object of it ever
	// exists, and Crossplane grants nobody access to it.
	if strings.HasSuffix(c.Spec.Group, ".fn.crossplane.io") {
		return ""
	}
	for _, o := range c.Metadata.OwnerReferences {
		if o.Kind == "Function" || o.Kind == "FunctionRevision" {
			return ""
		}
	}
	for _, cat := range c.Spec.Names.Categories {
		switch cat {
		case "managed":
			return semantics.RoleManaged
		case "composite":
			return semantics.RoleComposite
		case "claim":
			return semantics.RoleClaim
		}
	}
	// Providers do not agree on the category of their configs: Upbound's
	// AWS, Azure and GCP providers say "providerconfig", provider-kubernetes,
	// provider-helm and those built from the upjet template say "provider".
	for _, cat := range c.Spec.Names.Categories {
		if cat == "provider" || cat == "providerconfig" {
			return semantics.RoleProvider
		}
	}
	// And one that sets no category at all is still a config when a
	// provider installed it under that name.
	if k := c.Spec.Names.Kind; k == "ProviderConfig" || k == "ClusterProviderConfig" {
		for _, o := range c.Metadata.OwnerReferences {
			if o.Kind == "Provider" || o.Kind == "ProviderRevision" {
				return semantics.RoleProvider
			}
		}
	}
	if c.Spec.Group == "crossplane.io" || strings.HasSuffix(c.Spec.Group, ".crossplane.io") {
		return semantics.RoleCore
	}
	return ""
}

// pkg names the package that installed the CRD. Crossplane makes the
// package an owner of everything it installs.
func (c *crd) pkg() string {
	for _, o := range c.Metadata.OwnerReferences {
		switch o.Kind {
		case "Provider", "Configuration", "Function":
			return o.Name
		}
	}
	return ""
}

// mrd names the ManagedResourceDefinition the CRD was generated from, if
// any. Providers built for Crossplane v2 install definitions, and Crossplane
// creates the CRD when one is activated; the provider then owns the
// definition, not the CRD.
func (c *crd) mrd() string {
	for _, o := range c.Metadata.OwnerReferences {
		if o.Kind == "ManagedResourceDefinition" {
			return o.Name
		}
	}
	return ""
}

func (c *crd) established() bool {
	for _, cond := range c.Status.Conditions {
		if cond.Type == "Established" {
			return cond.Status == "True"
		}
	}
	return false
}

// kind describes the resource to follow, at its storage version so the API
// server never has to convert on Planespotter's behalf.
func (c *crd) kind(role string) (index.Kind, bool) {
	for _, v := range c.Spec.Versions {
		if v.Storage && v.Served {
			return index.Kind{ID: c.Spec.Group + "/" + c.Spec.Names.Plural, Group: c.Spec.Group, Version: v.Name,
				Kind: c.Spec.Names.Kind, Resource: c.Spec.Names.Plural, Namespaced: c.Spec.Scope == "Namespaced", Role: role,
				Package: c.pkg()}, true
		}
	}
	return index.Kind{}, false
}

type crdSink struct {
	g   *Ingester
	ctx context.Context
	// listed holds the CRDs seen since begin, to stop followers of CRDs that
	// were deleted while discovery was not watching.
	listed map[string]bool
}

func (s *crdSink) prepare() {}

func (s *crdSink) begin() { s.listed = map[string]bool{} }

func (s *crdSink) upsert(c *crd) {
	if s.listed != nil {
		s.listed[c.Metadata.Name] = true
	}
	role := c.role()
	k, ok := c.kind(role)
	if role == "" || !ok || !c.established() {
		s.g.stop(c.Metadata.Name)
		return
	}
	// A kind first followed because a composite referenced it is now known
	// to be a Crossplane kind: follow all of it instead.
	s.g.stop("composed:" + k.ID)
	s.g.start(s.ctx, c.Metadata.Name, k, "/apis/"+k.Group+"/"+k.Version+"/"+k.Resource, "", c.mrd())
}

func (s *crdSink) remove(c *crd) { s.g.stop(c.Metadata.Name) }

func (s *crdSink) synced() {
	s.g.mu.Lock()
	var gone []string
	for name := range s.g.workers {
		if !s.listed[name] && !strings.HasPrefix(name, "composed:") {
			gone = append(gone, name)
		}
	}
	s.g.mu.Unlock()
	for _, name := range gone {
		s.g.stop(name)
	}
	s.listed = nil
	s.g.ix.SetDiscovered()
	s.g.once.Do(func() { close(s.g.discovered) })
	s.g.log.Info("discovery complete", "kinds", s.g.ix.Status().KindTotal)
}

func (s *crdSink) failed(err error) {
	s.g.log.Error("cannot follow CustomResourceDefinitions", "error", err)
}

func (s *crdSink) resumed() { s.g.log.Info("following CustomResourceDefinitions again") }

// start begins following a kind, or restarts it if its version or scope changed.
func (g *Ingester) start(ctx context.Context, crdName string, k index.Kind, path, selector, mrd string) {
	g.mu.Lock()
	old, restart := g.workers[crdName]
	if restart {
		w := old
		same := w.kind.ID == k.ID && w.kind.Version == k.Version && w.kind.Namespaced == k.Namespaced && w.kind.Role == k.Role && w.kind.Package == k.Package
		if same {
			g.mu.Unlock()
			return
		}
	}
	wctx, cancel := context.WithCancel(ctx)
	w := &worker{kind: k, cancel: cancel, done: make(chan struct{})}
	g.workers[crdName] = w
	g.mu.Unlock()
	if restart {
		g.end(old)
	}

	g.ix.SetKind(k)
	f := &follower[slim, *slim]{c: g.c, path: path, selector: selector, pageSize: g.opts.PageSize, streaming: &g.streaming,
		sink: &kindSink{g: g, ctx: wctx, kind: k, mrd: mrd}, slots: g.slots, retry: g.opts.Retry}
	go func() {
		defer close(w.done)
		f.run(wctx)
	}()
}

func (g *Ingester) stop(crdName string) {
	g.mu.Lock()
	w, ok := g.workers[crdName]
	delete(g.workers, crdName)
	g.mu.Unlock()
	if ok {
		g.end(w)
	}
}

// end stops a worker and removes its kind, in that order and not before the
// follower has returned. A follower that was only told to stop can be in the
// middle of an object, and would write it after its kind was dropped: into
// nothing, or, when the kind is started again under the same name, into the
// kind of the follower that took its place. A kind has one follower at a
// time, and none once end returns.
//
// Only discovery and the lookup of composed kinds call this, never a
// follower of a kind, and a follower that is told to stop waits for nothing
// but its own context, so the wait is short.
func (g *Ingester) end(w *worker) {
	w.cancel()
	<-w.done
	g.ix.DropKind(w.kind.ID)
}

// ---- one kind ----

// slim gives semantics.Slim the methods follow needs.
type slim semantics.Slim

func (s *slim) resourceVersion() string    { return s.Metadata.ResourceVersion }
func (s *slim) annotation(k string) string { return s.Metadata.Annotations[k] }

type kindSink struct {
	g    *Ingester
	ctx  context.Context
	kind index.Kind
	// mrd is the definition the kind was generated from; its owner is the
	// provider, which is looked up before the first object is indexed.
	mrd string
}

func (s *kindSink) prepare() { s.resolveProvider() }

func (s *kindSink) begin() { s.g.ix.BeginSync(s.kind.ID) }

const mrdKind = "apiextensions.crossplane.io/managedresourcedefinitions"

// resolveProvider finds the provider behind a kind that came from a
// ManagedResourceDefinition. It waits, briefly, for the definitions to be
// indexed, so that objects are attributed from the first one.
func (s *kindSink) resolveProvider() {
	if s.mrd == "" || s.kind.Package != "" {
		return
	}
	q := query.Query{Terms: []query.Term{{Key: "kind", Value: "ManagedResourceDefinition"}, {Key: "name", Value: s.mrd}}}
	for deadline := time.Now().Add(30 * time.Second); ; {
		for _, d := range s.g.ix.Select(q, 50) {
			if d.Name != s.mrd || d.Core == nil {
				continue
			}
			for _, own := range d.Core.Owners {
				if own.Kind == "Provider" {
					s.kind.Package = own.Name
					s.g.ix.SetKind(s.kind)
					return
				}
			}
		}
		k, ok := s.g.ix.KindByID(mrdKind)
		if (ok && k.State != index.KindPending && k.State != index.KindSyncing) || time.Now().After(deadline) {
			return
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *kindSink) upsert(in *slim) {
	o := (*semantics.Slim)(in)
	if o.Kind == "" { // lists of built-in types omit these on items
		o.Kind, o.APIVersion = s.kind.Kind, strings.TrimPrefix(s.kind.Group+"/"+s.kind.Version, "/")
	}
	p := semantics.Project(o, s.kind.ID, s.kind.Role, s.g.in)
	p.Provider = s.kind.Package
	if len(p.Refs) > 0 && s.kind.Role == semantics.RoleComposite {
		s.g.noteRefs(s.ctx, p.Refs)
	}
	s.g.ix.Put(s.kind.ID, p)
}

func (s *kindSink) remove(o *slim) { s.g.ix.Delete(s.kind.ID, o.Metadata.UID) }

func (s *kindSink) synced() {
	s.g.ix.EndSync(s.kind.ID)
}

func (s *kindSink) failed(err error) {
	if s.ctx.Err() != nil {
		return
	}
	state := index.KindFailed
	if kube.IsStatus(err, http.StatusForbidden) {
		state = index.KindForbidden
	}
	s.g.ix.SetKindState(s.kind.ID, state, err.Error())
	s.g.log.Warn("cannot follow kind", "kind", s.kind.ID, "state", state, "error", err)
}

// resumed clears the failure: the watch continues from where it stopped,
// so what the index holds of this kind is current again.
func (s *kindSink) resumed() {
	s.g.ix.SetKindState(s.kind.ID, index.KindSynced, "")
	s.g.log.Info("following kind again", "kind", s.kind.ID)
}
