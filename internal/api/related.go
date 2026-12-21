package api

import (
	"sort"
	"strings"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// This file is where Crossplane's object model becomes navigation: for any
// object, the other objects that explain it, and the lists it leads to.

// relation is one object that explains this one: the composition a composite
// was rendered from, the provider behind a managed resource, the resource a
// usage protects.
type relation struct {
	// Label says what the other object is to this one.
	Label string `json:"label"`
	// Object is set when the other object is indexed.
	Object *row `json:"object,omitempty"`
	// Text names it when it is not: deleted, not readable, or not an object.
	Text string `json:"text,omitempty"`
	Note string `json:"note,omitempty"`
}

// link is a list this object leads to, as a filter, with its size.
type link struct {
	Label   string `json:"label"`
	Query   string `json:"query"`
	Total   int    `json:"total"`
	Unready int    `json:"unready"`
}

const scanLimit = 5000

func terms(kv ...string) query.Query {
	var q query.Query
	for i := 0; i+1 < len(kv); i += 2 {
		q.Terms = append(q.Terms, query.Term{Key: kv[i], Value: kv[i+1]})
	}
	return q
}

type relator struct {
	ix   *index.Index
	o    *semantics.Obj
	rels []relation
	lnks []link
	// cat is the catalog, made the first time something is not found.
	cat *catalog
}

func (r *relator) catalog() catalog {
	if r.cat == nil {
		c := catalogOf(r.ix)
		r.cat = &c
	}
	return *r.cat
}

// catalog is what can be said about something that was looked for and not
// found: that it does not exist only where its kind has been read in full.
// A kind that is still being listed, or that the API server refuses, holds
// nothing here whatever the cluster holds.
type catalog struct {
	// discovered is false until every kind the cluster has is known.
	discovered bool
	// read is the kinds listed in full, as Kind.group, and core the same
	// for Crossplane's own kinds by name alone.
	read, core map[string]bool
}

func catalogOf(ix *index.Index) catalog {
	c := catalog{discovered: ix.Status().State != "discovering", read: map[string]bool{}, core: map[string]bool{}}
	for _, k := range ix.Kinds() {
		if k.State != index.KindSynced {
			continue
		}
		c.read[k.Kind+"."+k.Group] = true
		if k.Role == semantics.RoleCore {
			c.core[k.Kind] = true
		}
	}
	return c
}

// config says whether a provider config that was not found is known not to
// exist. id is as Index.configOf names it.
func (c catalog) config(id string) bool {
	if strings.HasPrefix(id, "?") {
		// No such kind of config: only once every kind is known.
		return c.discovered
	}
	return c.read[id[:strings.Index(id, "/")]]
}

// absent is the note for something not found: "(not found)" where that is
// known, and otherwise that it could not be looked for.
func absent(known bool) string {
	if known {
		return "(not found)"
	}
	return "(its kind is not read, so it may exist)"
}

func (r *relator) object(label string, o *semantics.Obj, note string) {
	x := toRow(o)
	r.rels = append(r.rels, relation{Label: label, Object: &x, Note: note})
}

func (r *relator) text(label, text, note string) {
	if text != "" {
		r.rels = append(r.rels, relation{Label: label, Text: text, Note: note})
	}
}

// named finds an object of one of the kinds by exact name. Crossplane's own
// kinds are cluster-scoped and few, so names are enough.
func (r *relator) named(name string, kinds ...string) *semantics.Obj {
	if name == "" {
		return nil
	}
	q := terms("name", name, "role", semantics.RoleCore)
	for _, k := range kinds {
		q.Terms = append(q.Terms, query.Term{Key: "kind", Value: k})
	}
	for _, o := range r.ix.Select(q, 200) {
		if o.Name == name {
			return o
		}
	}
	return nil
}

func (r *relator) ref(label, name, note string, kinds ...string) {
	if name == "" {
		return
	}
	if o := r.named(name, kinds...); o != nil {
		r.object(label, o, note)
		return
	}
	cat, known := r.catalog(), false
	for _, k := range kinds {
		known = known || cat.core[k]
	}
	r.text(label, name, strings.TrimSpace(note+" "+absent(known)))
}

func (r *relator) link(label string, q query.Query) {
	total, unready := r.ix.Count(q)
	if total > 0 {
		r.lnks = append(r.lnks, link{label, q.String(), total, unready})
	}
}

// core lists Crossplane's own objects of the given kinds.
func (r *relator) core(kinds ...string) []*semantics.Obj {
	q := terms("role", semantics.RoleCore)
	for _, k := range kinds {
		q.Terms = append(q.Terms, query.Term{Key: "kind", Value: k})
	}
	out := r.ix.Select(q, scanLimit)
	n := 0
	for _, o := range out {
		if o.Core != nil {
			out[n] = o
			n++
		}
	}
	return out[:n]
}

func relate(ix *index.Index, o *semantics.Obj) ([]relation, []link) {
	r := &relator{ix: ix, o: o}
	g := semantics.Group(o.APIVersion)

	switch o.Role {
	case semantics.RoleComposite, semantics.RoleClaim:
		// What defines this kind, and what it was rendered from.
		for _, x := range r.core("CompositeResourceDefinition") {
			if c := x.Core; c != nil && c.Group == g && (c.XRKind == o.Kind || c.ClaimKind == o.Kind) {
				r.object("Defined by", x, "")
			}
		}
		r.ref("Composition", o.Composition, "", "Composition")
		// Whether it is on the newest revision is what a rollout is about.
		note := ""
		if cur := r.currentRevision(o.Composition); cur != nil && o.Revision != "" {
			switch {
			case cur.Name == o.Revision:
				note = "the current one"
			case o.UpdatePolicy == "Manual":
				note = "not the current one, " + cur.Name + "; it stays until it is moved by hand"
			default:
				note = "not the current one, " + cur.Name
			}
		}
		r.ref("Composition revision", o.Revision, note, "CompositionRevision")
	case semantics.RoleManaged:
		r.ref("Provider", o.Provider, "installed this kind", "Provider")
		r.providerConfig()
	case semantics.RoleProvider:
		r.ref("Provider", o.Provider, "installed this kind", "Provider")
		if o.Config != "" {
			r.link("Managed resources using this config", terms("role", semantics.RoleManaged, "config", o.Config))
		}
	case semantics.RoleCore:
		r.coreRelations()
	}
	r.usages()
	return r.rels, r.lnks
}

// providerConfig finds the config a managed resource authenticates with:
// the one of the kind its reference names, in its provider's base group.
// The index has worked out which that is; see Index.configOf.
func (r *relator) providerConfig() {
	o := r.o
	if o.ProviderConfig == "" {
		return
	}
	if !strings.HasPrefix(o.Config, "?") {
		for _, c := range r.ix.Select(terms("role", semantics.RoleProvider, "config", o.Config), 2) {
			r.object("Provider config", c, "credentials and settings used to reach the provider")
			return
		}
	}
	r.text("Provider config", o.ProviderConfig, absent(r.catalog().config(o.Config)))
}

func (r *relator) coreRelations() {
	o, c := r.o, r.o.Core
	if c == nil {
		return
	}
	switch o.Kind {
	case "Provider", "Function", "Configuration":
		r.ref("Active revision", c.CurrentRevision, "", o.Kind+"Revision")
		r.link("Revisions", terms("kind", o.Kind+"Revision", "label", "pkg.crossplane.io/package="+o.Name))
		r.link("Managed resources", terms("role", semantics.RoleManaged, "provider", o.Name))
		r.link("Provider configs", terms("role", semantics.RoleProvider, "provider", o.Name))
		if o.Kind == "Function" {
			for _, comp := range r.core("Composition") {
				for _, st := range comp.Core.Functions {
					if st.Function == o.Name {
						r.object("Used by composition", comp, "step "+st.Name)
						break
					}
				}
			}
		}
		if o.Kind == "Configuration" {
			for _, x := range r.core("CompositeResourceDefinition", "Composition") {
				for _, own := range x.Core.Owners {
					if own.Kind == "Configuration" && own.Name == o.Name {
						r.object("Installs", x, "")
						break
					}
				}
			}
		}
	case "ProviderRevision", "FunctionRevision", "ConfigurationRevision":
		r.ref("Revision of", c.ParentPackage, c.DesiredState, strings.TrimSuffix(o.Kind, "Revision"))
	case "CompositeResourceDefinition":
		for _, comp := range r.core("Composition") {
			if f := comp.Core.For; f != nil && f.Kind == c.XRKind && semantics.Group(f.APIVersion) == c.Group {
				r.object("Composition", comp, "renders "+c.XRKind)
			}
		}
		r.link(c.XRKind+" composites", terms("kind", c.XRKind, "group", c.Group))
		if c.ClaimKind != "" {
			r.link(c.ClaimKind+" claims", terms("kind", c.ClaimKind, "group", c.Group))
		}
	case "Composition", "CompositionRevision":
		if o.Kind == "CompositionRevision" {
			r.ref("Revision of", c.CompositionName, "", "Composition")
		}
		if f := c.For; f != nil {
			found := false
			for _, x := range r.core("CompositeResourceDefinition") {
				if x.Core.XRKind == f.Kind && x.Core.Group == semantics.Group(f.APIVersion) {
					r.object("Renders", x, f.Kind)
					found = true
				}
			}
			if !found {
				r.text("Renders", f.Kind+" ("+f.APIVersion+")", "no definition found")
			}
		}
		for _, st := range c.Functions {
			r.ref("Pipeline step: "+st.Name, st.Function, "", "Function")
		}
		if o.Kind == "Composition" {
			r.link("Composites rendered from it", terms("role", semantics.RoleComposite, "composition", o.Name))
			r.revisionsInUse(o.Name)
			r.link("Revisions", terms("kind", "CompositionRevision", "label", "crossplane.io/composition-name="+o.Name))
		} else {
			r.link("Composites on this revision", terms("role", semantics.RoleComposite, "revision", o.Name))
		}
	case "Usage", "ClusterUsage":
		r.usageEnd("Protects", c.Of, "cannot be deleted while this usage exists")
		r.usageEnd("On behalf of", c.By, "")
		r.text("Reason", c.Reason, "")
	}
	for _, own := range c.Owners {
		switch own.Kind {
		case "Configuration", "Provider", "Function":
			r.ref("Installed by", own.Name, "", own.Kind)
		}
	}
}

// currentRevision is the newest revision of a composition: the one a
// composite moves to, unless it is told to stay where it is.
func (r *relator) currentRevision(composition string) *semantics.Obj {
	if composition == "" {
		return nil
	}
	var cur *semantics.Obj
	for _, rev := range r.core("CompositionRevision") {
		if rev.Core.CompositionName == composition && (cur == nil || rev.Core.Revision > cur.Core.Revision) {
			cur = rev
		}
	}
	return cur
}

// revisionsInUse says how a composition's composites are spread over its
// revisions: after a change, which have moved to the new one and which
// have not, and how each group is doing.
func (r *relator) revisionsInUse(composition string) {
	q := terms("role", semantics.RoleComposite, "composition", composition)
	res := r.ix.Facets(q, "revision")
	cur := r.currentRevision(composition)
	names := make([]string, 0, len(res.Facets["revision"]))
	for name := range res.Facets["revision"] {
		names = append(names, name)
	}
	// The current revision first, then the others, newest name first.
	sort.Slice(names, func(i, j int) bool {
		ci, cj := cur != nil && names[i] == cur.Name, cur != nil && names[j] == cur.Name
		if ci != cj {
			return ci
		}
		return names[i] > names[j]
	})
	for _, name := range names {
		label := "On " + name
		switch {
		case cur != nil && name == cur.Name:
			label += ", the current revision"
		case r.named(name, "CompositionRevision") == nil:
			label += ", a revision that no longer exists"
		default:
			label += ", an older revision"
		}
		lq := terms("role", semantics.RoleComposite, "composition", composition, "revision", name)
		r.lnks = append(r.lnks, link{label, lq.String(), res.Facets["revision"][name], res.Unready["revision"][name]})
	}
}

func (r *relator) usageEnd(label string, ref *semantics.Ref, note string) {
	if ref == nil {
		return
	}
	if x, ok := r.ix.Find(r.o, *ref); ok {
		r.object(label, x, note)
		return
	}
	if ref.Name == "" {
		r.text(label, ref.Kind+" (by selector)", note)
		return
	}
	r.text(label, ref.Kind+" "+ref.Name, strings.TrimSpace(note+" (not found)"))
}

// usages says what protects this object from deletion, and what it protects.
func (r *relator) usages() {
	o := r.o
	if o.Core != nil && (o.Kind == "Usage" || o.Kind == "ClusterUsage") {
		return
	}
	is := func(u *semantics.Obj, ref *semantics.Ref) bool {
		if ref == nil || ref.Name != o.Name || ref.Kind != o.Kind || semantics.Group(ref.APIVersion) != semantics.Group(o.APIVersion) {
			return false
		}
		ns := ref.Namespace
		if ns == "" {
			ns = u.Namespace
		}
		return o.Namespace == "" || ns == o.Namespace
	}
	for _, u := range r.core("Usage", "ClusterUsage") {
		c := u.Core
		if c == nil {
			continue
		}
		if is(u, c.Of) {
			r.object("In use: protected by usage", u, c.Reason)
		}
		if is(u, c.By) {
			r.object("Uses, through usage", u, c.Reason)
		}
	}
}
