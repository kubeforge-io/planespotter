package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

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
			if f := comp.Core.For; f != nil && f.Kind == c.XRKind && semantics.Group(f.APIVersion) == c.Group {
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
	healthy, unhealthy := ix.Changes(time.Now(), 24)
	writeJSON(w, http.StatusOK, map[string]any{
		"platform": platform, "workload": workload, "errors": clusters, "errorTotal": total, "unreadable": gaps,
		"missing": missingReferences(ix),
		// The last day by the hour, the most recent hour last.
		"changes": map[string][]int{"healthy": healthy, "unhealthy": unhealthy},
	})
}

// missing is something resources point at that does not exist. Each
// resource says so on its own page; here they are added up, because one
// missing provider config is why a thousand resources cannot be reconciled.
type missing struct {
	// What is the kind of thing: "Provider config", "Composition",
	// "Composition revision" or "Function".
	What string `json:"what"`
	Name string `json:"name"`
	// Detail says more about what is absent, where there is more to say.
	Detail string `json:"detail,omitempty"`
	// Query selects what points at it, and Count is how many that is.
	Query   string `json:"query,omitempty"`
	Count   int    `json:"count"`
	Unready int    `json:"unready"`
	// By is what refers to it, in words: "managed resources", "composites".
	By string `json:"by"`
	// UID is an object that shows the reference, for one that no query selects.
	UID string `json:"uid,omitempty"`
}

func missingReferences(ix *index.Index) []missing {
	out := []missing{}
	rel := &relator{ix: ix}
	// Missing is only said of a kind that has been read in full: one that
	// is still being listed, or that may not be read, holds nothing here
	// whatever the cluster holds.
	cat := catalogOf(ix)
	exists := map[string]bool{}
	for _, k := range []string{"Composition", "CompositionRevision", "Function"} {
		for _, o := range rel.core(k) {
			exists[k+"/"+o.Name] = true
		}
	}

	// Provider configs: either no config of that name exists, or the
	// cluster has no such kind of config at all.
	managed := terms("role", semantics.RoleManaged)
	res := ix.Facets(managed, "providerconfig")
	for id, n := range res.Facets["providerconfig"] {
		name := id[strings.LastIndex(id, "/")+1:]
		m := missing{What: "Provider config", Name: name, Count: n, Unready: res.Unready["providerconfig"][id], By: "managed resources",
			Query: terms("role", semantics.RoleManaged, "config", id).String()}
		switch {
		case !cat.config(id):
			continue
		case strings.HasPrefix(id, "?"):
			m.Detail = "the cluster has no " + strings.TrimPrefix(id[:strings.Index(id, "/")], "?") + " for these resources' provider"
		case len(ix.Select(terms("role", semantics.RoleProvider, "config", id), 1)) == 0:
			m.Detail = id[:strings.Index(id, "/")]
			if parts := strings.Split(id, "/"); len(parts) == 3 {
				m.Detail += " in namespace " + parts[1]
			}
		default:
			continue
		}
		out = append(out, m)
	}

	// Compositions and their revisions, as composites and claims name them.
	named := ix.Facets(query.Query{}, "composition", "revision")
	for _, ref := range []struct{ key, kind, what string }{
		{"composition", "Composition", "Composition"}, {"revision", "CompositionRevision", "Composition revision"},
	} {
		if !cat.core[ref.kind] {
			continue
		}
		for name, n := range named.Facets[ref.key] {
			if !exists[ref.kind+"/"+name] {
				out = append(out, missing{What: ref.what, Name: name, Count: n, Unready: named.Unready[ref.key][name], By: "composites",
					Query: terms(ref.key, name).String()})
			}
		}
	}

	// Functions a pipeline calls. Nothing is rendered by a composition
	// with a step whose function is not installed.
	calls := map[string]*missing{}
	for _, comp := range rel.core("Composition") {
		if !cat.core["Function"] {
			break
		}
		seen := map[string]bool{}
		for _, st := range comp.Core.Functions {
			if st.Function == "" || exists["Function/"+st.Function] || seen[st.Function] {
				continue
			}
			seen[st.Function] = true
			m := calls[st.Function]
			if m == nil {
				m = &missing{What: "Function", Name: st.Function, By: "compositions", UID: comp.UID, Detail: "called by step " + st.Name + " of " + comp.Name}
				calls[st.Function] = m
			} else if m.Count == 1 {
				m.Detail += " and others"
			}
			m.Count++
		}
	}
	for _, m := range calls {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].What != out[j].What {
			return out[i].What < out[j].What
		}
		return out[i].Name < out[j].Name
	})
	return out
}
