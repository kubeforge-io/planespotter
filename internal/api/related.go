package api

import (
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

func group(apiVersion string) string {
	if g, _, ok := strings.Cut(apiVersion, "/"); ok {
		return g
	}
	return ""
}

type relator struct {
	ix   *index.Index
	o    *semantics.Obj
	rels []relation
	lnks []link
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
	r.text(label, name, strings.TrimSpace(note+" (not found)"))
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
	g := group(o.APIVersion)

	switch o.Role {
	case semantics.RoleComposite, semantics.RoleClaim:
		// What defines this kind, and what it was rendered from.
		for _, x := range r.core("CompositeResourceDefinition") {
			if c := x.Core; c != nil && c.Group == g && (c.XRKind == o.Kind || c.ClaimKind == o.Kind) {
				r.object("Defined by", x, "")
			}
		}
		r.ref("Composition", o.Composition, "", "Composition")
		r.ref("Composition revision", o.Revision, "", "CompositionRevision")
	case semantics.RoleManaged:
		r.ref("Provider", o.Provider, "installed this kind", "Provider")
		r.providerConfig()
	case semantics.RoleProvider:
		r.ref("Provider", o.Provider, "installed this kind", "Provider")
		if o.Provider != "" && strings.HasSuffix(o.Kind, "ProviderConfig") {
			r.link("Managed resources using this config", terms("role", semantics.RoleManaged, "provider", o.Provider, "providerconfig", o.Name))
		}
	case semantics.RoleCore:
		r.coreRelations()
	}
	r.usages()
	return r.rels, r.lnks
}

// providerConfig finds the config a managed resource authenticates with. A
// provider's configs live in the provider's base group: a Bucket in
// s3.aws.upbound.io uses a ProviderConfig in aws.upbound.io.
func (r *relator) providerConfig() {
	o := r.o
	if o.ProviderConfig == "" {
		return
	}
	g := group(o.APIVersion)
	var best *semantics.Obj
	for _, c := range r.ix.Select(terms("role", semantics.RoleProvider, "name", o.ProviderConfig), 200) {
		cg := group(c.APIVersion)
		if c.Name != o.ProviderConfig || !strings.HasSuffix(c.Kind, "ProviderConfig") || !(g == cg || strings.HasSuffix(g, "."+cg)) {
			continue
		}
		// A namespaced config wins over a cluster one only in the resource's own namespace.
		if c.Namespace != "" && c.Namespace != o.Namespace {
			continue
		}
		if best == nil || len(cg) > len(group(best.APIVersion)) || (c.Namespace != "" && best.Namespace == "") {
			best = c
		}
	}
	if best != nil {
		r.object("Provider config", best, "credentials and settings used to reach the provider")
	} else {
		r.text("Provider config", o.ProviderConfig, "(not found)")
	}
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
			if f := comp.Core.For; f != nil && f.Kind == c.XRKind && group(f.APIVersion) == c.Group {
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
				if x.Core.XRKind == f.Kind && x.Core.Group == group(f.APIVersion) {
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
			r.link("Revisions", terms("kind", "CompositionRevision", "label", "crossplane.io/composition-name="+o.Name))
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
		if ref == nil || ref.Name != o.Name || ref.Kind != o.Kind || group(ref.APIVersion) != group(o.APIVersion) {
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
