package ingest

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// compositeLabel is on every resource a composite composes.
const compositeLabel = "crossplane.io/composite"

type gvk struct{ apiVersion, kind string }

// noteRefs is called for every composite. A composite can compose any kind,
// not only Crossplane ones: a ConfigMap, a Deployment, another operator's
// resource. Such a kind is followed from the first time one is referenced,
// and only for objects that carry the composite label.
func (g *Ingester) noteRefs(ctx context.Context, refs []semantics.Ref) {
	for _, r := range refs {
		k := gvk{r.APIVersion, r.Kind}
		if _, dup := g.refKinds.LoadOrStore(k, true); dup {
			continue
		}
		select {
		case g.refQueue <- k:
		case <-ctx.Done():
		}
	}
}

// followComposed resolves referenced kinds once discovery is complete, so a
// kind that a CRD is about to announce is not mistaken for a foreign one.
func (g *Ingester) followComposed(ctx context.Context) {
	select {
	case <-g.discovered:
	case <-ctx.Done():
		return
	}
	for {
		select {
		case k := <-g.refQueue:
			g.followKind(ctx, k)
		case <-ctx.Done():
			return
		}
	}
}

func (g *Ingester) followKind(ctx context.Context, k gvk) {
	group, version, _ := strings.Cut(k.apiVersion, "/")
	path := "/apis/" + k.apiVersion
	if version == "" { // the core group
		group, version, path = "", k.apiVersion, "/api/"+k.apiVersion
	}
	if g.ix.Follows(group, k.kind) || (group == "" && k.kind == "Secret") {
		return
	}
	resp, err := g.c.Get(ctx, path, nil)
	if err != nil {
		g.log.Warn("cannot look up a composed kind", "apiVersion", k.apiVersion, "kind", k.kind, "error", err)
		g.refKinds.Delete(k) // the next composite that references it tries again
		return
	}
	var list struct {
		Resources []struct {
			Name       string   `json:"name"`
			Kind       string   `json:"kind"`
			Namespaced bool     `json:"namespaced"`
			Verbs      []string `json:"verbs"`
		} `json:"resources"`
	}
	err = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if err != nil {
		g.refKinds.Delete(k)
		return
	}
	for _, r := range list.Resources {
		if r.Kind != k.kind || strings.Contains(r.Name, "/") || !slices.Contains(r.Verbs, "watch") {
			continue
		}
		kind := index.Kind{ID: group + "/" + r.Name, Group: group, Version: version, Kind: r.Kind, Resource: r.Name,
			Namespaced: r.Namespaced, Role: semantics.RoleComposed}
		g.start(ctx, "composed:"+kind.ID, kind, path+"/"+r.Name, compositeLabel, "")
		return
	}
}
