package semantics

import "strings"

// Core holds what Planespotter keeps about Crossplane's own objects beyond
// what every object has: packages, definitions, compositions and usages.
// It is nil for everything else, which is nearly everything.
type Core struct {
	// Packages (Provider, Function, Configuration) and their revisions.
	Package         string // the image a package or revision installs
	CurrentRevision string // on a package: the name of its active revision
	ParentPackage   string // on a revision: the package it belongs to
	DesiredState    string // on a revision: Active or Inactive
	Revision        int64  // on a package or composition revision

	// CompositeResourceDefinitions.
	Group     string
	XRKind    string
	ClaimKind string
	Scope     string // Namespaced, Cluster or LegacyCluster
	Versions  []string

	// Compositions and their revisions.
	For             *Ref // the composite type it is for; only APIVersion and Kind are set
	Mode            string
	Functions       []Step // the pipeline
	CompositionName string // on a revision: the composition it is a revision of

	// Usages: Of may not be deleted while By exists.
	Of, By *Ref
	Reason string

	// Owners are the objects that installed this one, a package for example.
	Owners []Owner
}

// Step is one step of a composition's pipeline.
type Step struct{ Name, Function string }

// Owner is an owner reference.
type Owner struct{ Kind, Name, UID string }

// coreSpec is the part of spec and status read only for Crossplane's own
// kinds. Composites have user-defined fields at the top of spec, which may
// carry the same names with other meanings, so none of this is looked at
// for them.
type coreSpec struct {
	Package      string                 `json:"package"`
	Image        string                 `json:"image"`
	DesiredState string                 `json:"desiredState"`
	Revision     int64                  `json:"revision"`
	Group        string                 `json:"group"`
	Scope        string                 `json:"scope"`
	Mode         string                 `json:"mode"`
	Reason       string                 `json:"reason"`
	Names        *struct{ Kind string } `json:"names"`
	ClaimNames   *struct{ Kind string } `json:"claimNames"`
	Versions     []struct {
		Name   string `json:"name"`
		Served bool   `json:"served"`
	} `json:"versions"`
	CompositeTypeRef *Ref `json:"compositeTypeRef"`
	Pipeline         []struct {
		Step        string   `json:"step"`
		FunctionRef *nameRef `json:"functionRef"`
	} `json:"pipeline"`
	Of *usageRef `json:"of"`
	By *usageRef `json:"by"`
}

type usageRef struct {
	APIVersion  string `json:"apiVersion"`
	Kind        string `json:"kind"`
	ResourceRef *struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"resourceRef"`
}

func (u *usageRef) ref(in *Interner) *Ref {
	if u == nil {
		return nil
	}
	r := &Ref{APIVersion: in.S(u.APIVersion), Kind: in.S(u.Kind)}
	if u.ResourceRef != nil {
		r.Name, r.Namespace = strings.Clone(u.ResourceRef.Name), in.S(u.ResourceRef.Namespace)
	}
	return r
}

const (
	labelPackage         = "pkg.crossplane.io/package"
	labelCompositionName = "crossplane.io/composition-name"
)

func projectCore(s *Slim, in *Interner) *Core {
	c := &Core{}
	{
		sp := &s.Spec.coreSpec
		c.Package = in.S(sp.Package + sp.Image) // packages have one, revisions the other
		c.DesiredState, c.Revision = in.S(sp.DesiredState), sp.Revision
		c.Group, c.Scope, c.Mode, c.Reason = in.S(sp.Group), in.S(sp.Scope), in.S(sp.Mode), strings.Clone(sp.Reason)
		if sp.Names != nil {
			c.XRKind = in.S(sp.Names.Kind)
		}
		if sp.ClaimNames != nil {
			c.ClaimKind = in.S(sp.ClaimNames.Kind)
		}
		for _, v := range sp.Versions {
			if v.Served {
				c.Versions = append(c.Versions, in.S(v.Name))
			}
		}
		if t := sp.CompositeTypeRef; t != nil {
			c.For = &Ref{APIVersion: in.S(t.APIVersion), Kind: in.S(t.Kind)}
		}
		for _, p := range sp.Pipeline {
			st := Step{Name: in.S(p.Step)}
			if p.FunctionRef != nil {
				st.Function = in.S(p.FunctionRef.Name)
			}
			c.Functions = append(c.Functions, st)
		}
		c.Of, c.By = sp.Of.ref(in), sp.By.ref(in)
	}
	c.CurrentRevision = in.S(s.Status.CurrentRevision)
	c.ParentPackage = in.S(s.Metadata.Labels[labelPackage])
	c.CompositionName = in.S(s.Metadata.Labels[labelCompositionName])
	for _, r := range s.Metadata.OwnerReferences {
		c.Owners = append(c.Owners, Owner{in.S(r.Kind), in.S(r.Name), strings.Clone(r.UID)})
	}
	return c
}
