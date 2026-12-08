package api

import (
	"net/http"
	"sort"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

type count struct {
	Total   int `json:"total"`
	Unready int `json:"unready"`
}

func countOf(ix *index.Index, kv ...string) count {
	t, u := ix.Count(terms(kv...))
	return count{t, u}
}

// pkg is one provider, function or configuration, with what it brought.
type pkg struct {
	row
	Image     string `json:"image"`
	Revision  string `json:"revision,omitempty"`
	Installed string `json:"installed"`
	Healthy   string `json:"healthy"`
	// Kinds is how many kinds the package installed; Managed counts their objects.
	Kinds   int   `json:"kinds"`
	Managed count `json:"managed"`
	// Compositions is, for a function, how many compositions call it.
	Compositions int `json:"compositions"`
}

func packages(ix *index.Index, w http.ResponseWriter, _ *http.Request) {
	kinds := map[string]int{}
	for _, k := range ix.Kinds() {
		if k.Package != "" {
			kinds[k.Package]++
		}
	}
	uses := map[string]int{}
	rel := &relator{ix: ix}
	for _, comp := range rel.core("Composition") {
		seen := map[string]bool{}
		for _, st := range comp.Core.Functions {
			if !seen[st.Function] {
				seen[st.Function] = true
				uses[st.Function]++
			}
		}
	}
	out := []pkg{}
	for _, o := range rel.core("Provider", "Function", "Configuration") {
		if o.Core == nil {
			continue
		}
		p := pkg{row: toRow(o), Image: o.Core.Package, Revision: o.Core.CurrentRevision,
			Installed: tri(o.Cond("Installed")), Healthy: tri(o.Cond("Healthy")), Kinds: kinds[o.Name]}
		switch o.Kind {
		case "Provider":
			p.Managed = countOf(ix, "role", semantics.RoleManaged, "provider", o.Name)
		case "Function":
			p.Compositions = uses[o.Name]
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	writeJSON(w, http.StatusOK, map[string]any{"packages": out})
}

// apiDef is one API a platform team offers: a definition, the compositions
// that implement it, and how many of it exist.
type apiDef struct {
	row
	Group        string   `json:"group"`
	XRKind       string   `json:"xrKind"`
	ClaimKind    string   `json:"claimKind,omitempty"`
	Scope        string   `json:"scope,omitempty"`
	Versions     []string `json:"versions"`
	Established  string   `json:"established"`
	Offered      string   `json:"offered,omitempty"`
	Compositions []row    `json:"compositions"`
	Composites   count    `json:"composites"`
	Claims       count    `json:"claims"`
	InstalledBy  string   `json:"installedBy,omitempty"`
}

func apis(ix *index.Index, w http.ResponseWriter, _ *http.Request) {
	rel := &relator{ix: ix}
	comps := rel.core("Composition")
	out := []apiDef{}
	for _, x := range rel.core("CompositeResourceDefinition") {
		c := x.Core
		if c == nil {
			continue
		}
		a := apiDef{row: toRow(x), Group: c.Group, XRKind: c.XRKind, ClaimKind: c.ClaimKind, Scope: c.Scope, Versions: c.Versions,
			Established: tri(x.Cond("Established")), Offered: tri(x.Cond("Offered")), Compositions: []row{},
			Composites: countOf(ix, "kind", c.XRKind, "group", c.Group)}
		if c.ClaimKind != "" {
			a.Claims = countOf(ix, "kind", c.ClaimKind, "group", c.Group)
		}
		for _, comp := range comps {
			if f := comp.Core.For; f != nil && f.Kind == c.XRKind && group(f.APIVersion) == c.Group {
				a.Compositions = append(a.Compositions, toRow(comp))
			}
		}
		for _, own := range c.Owners {
			if own.Kind == "Configuration" {
				a.InstalledBy = own.Name
			}
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].XRKind < out[j].XRKind
	})
	writeJSON(w, http.StatusOK, map[string]any{"apis": out})
}

// overview is the first page: is the control plane itself well, and where
// are the problems.
func overview(ix *index.Index, w http.ResponseWriter, _ *http.Request) {
	type line struct {
		Label string `json:"label"`
		Query string `json:"query"`
		count
	}
	add := func(out *[]line, label string, kv ...string) {
		q := terms(kv...)
		t, u := ix.Count(q)
		*out = append(*out, line{label, q.String(), count{t, u}})
	}
	var platform, workload []line
	add(&platform, "Providers", "role", semantics.RoleCore, "kind", "Provider")
	add(&platform, "Functions", "role", semantics.RoleCore, "kind", "Function")
	add(&platform, "Configurations", "role", semantics.RoleCore, "kind", "Configuration")
	add(&platform, "Definitions (XRDs)", "role", semantics.RoleCore, "kind", "CompositeResourceDefinition")
	add(&platform, "Compositions", "role", semantics.RoleCore, "kind", "Composition")
	add(&platform, "Provider configs", "role", semantics.RoleProvider)
	// Shown only where they are in use.
	optional := func(label string, kinds ...string) {
		q := terms("role", semantics.RoleCore)
		for _, k := range kinds {
			q.Terms = append(q.Terms, query.Term{Key: "kind", Value: k})
		}
		if t, u := ix.Count(q); t > 0 {
			platform = append(platform, line{label, q.String(), count{t, u}})
		}
	}
	optional("Managed resource definitions", "ManagedResourceDefinition")
	optional("Environment configs", "EnvironmentConfig")
	optional("Usages", "Usage", "ClusterUsage")
	optional("Operations", "Operation", "CronOperation", "WatchOperation")
	add(&workload, "Claims", "role", semantics.RoleClaim)
	add(&workload, "Composites", "role", semantics.RoleComposite)
	add(&workload, "Managed resources", "role", semantics.RoleManaged)
	add(&workload, "Other composed resources", "role", semantics.RoleComposed)

	// What cannot be read is a gap in the picture, not a fault of the
	// platform: it is listed apart, with what would close it.
	type gap struct {
		Kind       string `json:"kind"`
		Group      string `json:"group"`
		Resource   string `json:"resource"`
		Namespaced bool   `json:"namespaced"`
		Package    string `json:"package,omitempty"`
		// Forbidden is true when the API server refused; otherwise the
		// kind is failing for another reason, given in Error.
		Forbidden bool   `json:"forbidden"`
		Error     string `json:"error,omitempty"`
	}
	gaps := []gap{}
	for _, k := range ix.Kinds() {
		switch k.State {
		case index.KindForbidden:
			gaps = append(gaps, gap{k.Kind, k.Group, k.Resource, k.Namespaced, k.Package, true, ""})
		case index.KindFailed:
			gaps = append(gaps, gap{k.Kind, k.Group, k.Resource, k.Namespaced, k.Package, false, k.Error})
		}
	}
	clusters, total := ix.Errors(5)
	writeJSON(w, http.StatusOK, map[string]any{
		"platform": platform, "workload": workload, "errors": clusters, "errorTotal": total, "unreadable": gaps,
	})
}
