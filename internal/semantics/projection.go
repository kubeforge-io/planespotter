// Package semantics is the one place that knows Crossplane's shapes: which
// fields matter, how v1 and v2 differ, and what healthy means. Everything
// downstream works on the projections and states it produces.
package semantics

import (
	"strings"
	"sync"
	"time"
)

// State is the health of one object, as the UI shows it.
type State uint8

const (
	Unknown   State = iota // not ready yet, and nothing says why
	Healthy                // nothing that decides its health is False
	Unhealthy              // at least one gating condition is False
	Deleting               // has a deletion timestamp
	// Inactive is switched off on purpose: a package revision that is not
	// the current one, a managed resource definition nobody activated.
	Inactive
)

func (s State) String() string {
	return [...]string{"unknown", "healthy", "unhealthy", "deleting", "inactive"}[s]
}

// Role says what a kind plays in the Crossplane model.
const (
	RoleManaged   = "managed"
	RoleComposite = "composite"
	RoleClaim     = "claim"
	RoleProvider  = "providerconfig"
	RoleCore      = "crossplane"
	// RoleComposed is a kind that is not Crossplane's, followed because a
	// composite composes it.
	RoleComposed = "composed"
)

// Cond is one status condition.
type Cond struct {
	Type           string
	Status         int8 // 1 True, 0 False, -1 Unknown
	Reason         string
	Message        string
	LastTransition int64 // unix seconds
}

// Ref points at another object.
type Ref struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

// KV is one label.
type KV struct{ K, V string }

// Obj is the projection of one object: the fixed-shape record kept in memory
// instead of the object itself. It never holds spec.forProvider,
// status.atProvider, managedFields or arbitrary annotations.
type Obj struct {
	UID                string
	KindID             string // group/resource, the key of the kind catalog
	Role               string
	APIVersion, Kind   string
	Namespace, Name    string
	ResourceVersion    string
	Generation         int64
	ObservedGeneration int64
	Created            int64
	Labels             []KV
	Conditions         []Cond
	// Refs are the composed resources of a composite, or the composite of a claim.
	Refs           []Ref
	ClaimRef       *Ref
	Owner          string // UID of the controlling owner
	ExternalName   string
	ProviderConfig string
	// ProviderConfigKind is the kind the reference names, where it names
	// one: ProviderConfig or ClusterProviderConfig.
	ProviderConfigKind string
	// Config identifies the provider config a managed resource uses, or
	// the one a provider config object is: its kind, group, namespace and
	// name, since a name alone is shared by the configs of every provider.
	// The index sets it, because the group can only be told from the kinds
	// a cluster has. It starts with "?" when no such kind of config exists.
	Config      string
	Composition string
	Revision    string
	// UpdatePolicy says whether a composite moves to a new revision of its
	// composition by itself (Automatic, the default) or stays (Manual).
	UpdatePolicy string
	Finalizers   []string
	Deleting     bool
	Paused       bool

	// State and Summary are derived by Project.
	State State
	// Since is when the object got into the state it is in: the last
	// transition of the condition that says how it is doing. Zero for an
	// object that reports no such condition.
	Since   int64
	Summary string // the message of the condition that makes it unhealthy
	// ErrorText is Summary with identifiers removed, and ErrorID its short
	// name: resources failing the same way share both.
	ErrorText string
	ErrorID   string

	// Core is set for Crossplane's own kinds only.
	Core *Core
	// Provider is the package that installed this object's kind, if known.
	Provider string

	// Slot is the index's handle for the object. Nothing else reads it.
	Slot uint32
}

// Cond returns the condition of the given type, or nil.
func (o *Obj) Cond(typ string) *Cond {
	for i := range o.Conditions {
		if o.Conditions[i].Type == typ {
			return &o.Conditions[i]
		}
	}
	return nil
}

// Label returns a label's value.
func (o *Obj) Label(k string) (string, bool) {
	for _, l := range o.Labels {
		if l.K == k {
			return l.V, true
		}
	}
	return "", false
}

// Slim is the subset of an object's JSON the projection needs. Decoding into
// it lets the JSON decoder skip the provider payload without building it.
type Slim struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		UID               string            `json:"uid"`
		ResourceVersion   string            `json:"resourceVersion"`
		Generation        int64             `json:"generation"`
		CreationTimestamp string            `json:"creationTimestamp"`
		DeletionTimestamp *string           `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
		Annotations       map[string]string `json:"annotations"`
		Finalizers        []string          `json:"finalizers"`
		OwnerReferences   []struct {
			Kind       string `json:"kind"`
			Name       string `json:"name"`
			UID        string `json:"uid"`
			Controller bool   `json:"controller"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec struct {
		// Read for Crossplane's own kinds only.
		coreSpec
		// v1 composites keep these at the top of spec.
		ResourceRefs           []Ref    `json:"resourceRefs"`
		ClaimRef               *Ref     `json:"claimRef"`
		CompositionRef         *nameRef `json:"compositionRef"`
		CompositionRevisionRef *nameRef `json:"compositionRevisionRef"`
		// Automatic or Manual: whether it follows new revisions.
		CompositionUpdatePolicy string `json:"compositionUpdatePolicy"`
		// Claims point at their composite.
		ResourceRef *Ref `json:"resourceRef"`
		// Managed resources.
		ProviderConfigRef *struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"providerConfigRef"`
		// v2 composites keep Crossplane's fields under spec.crossplane.
		Crossplane *struct {
			ResourceRefs           []Ref    `json:"resourceRefs"`
			CompositionRef         *nameRef `json:"compositionRef"`
			CompositionRevisionRef *nameRef `json:"compositionRevisionRef"`
			// Automatic or Manual: whether it follows new revisions.
			CompositionUpdatePolicy string `json:"compositionUpdatePolicy"`
		} `json:"crossplane"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64  `json:"observedGeneration"`
		CurrentRevision    string `json:"currentRevision"`
		Conditions         []struct {
			Type               string `json:"type"`
			Status             string `json:"status"`
			Reason             string `json:"reason"`
			Message            string `json:"message"`
			LastTransitionTime string `json:"lastTransitionTime"`
		} `json:"conditions"`
	} `json:"status"`
}

type nameRef struct {
	Name string `json:"name"`
}

const (
	annotationExternalName = "crossplane.io/external-name"
	annotationPaused       = "crossplane.io/paused"
	// maxMessage bounds what one condition message can cost in memory.
	maxMessage = 2048
)

// Project reduces a decoded object to its projection. Strings are copied, so
// the projection does not keep the decode buffer alive, and values that
// repeat across objects are shared through in.
func Project(s *Slim, kindID, role string, in *Interner) *Obj {
	m := &s.Metadata
	o := &Obj{
		KindID: kindID, Role: role,
		UID: strings.Clone(m.UID), APIVersion: in.S(s.APIVersion), Kind: in.S(s.Kind),
		Namespace: in.S(m.Namespace), Name: strings.Clone(m.Name), ResourceVersion: strings.Clone(m.ResourceVersion),
		Generation: m.Generation, ObservedGeneration: s.Status.ObservedGeneration, Created: unix(m.CreationTimestamp),
		ExternalName: strings.Clone(m.Annotations[annotationExternalName]),
		Deleting:     m.DeletionTimestamp != nil,
		Paused:       m.Annotations[annotationPaused] == "true",
	}
	if len(m.Labels) > 0 {
		o.Labels = make([]KV, 0, len(m.Labels))
		for k, v := range m.Labels {
			o.Labels = append(o.Labels, KV{in.S(k), in.S(v)})
		}
	}
	for _, f := range m.Finalizers {
		o.Finalizers = append(o.Finalizers, in.S(f))
	}
	for _, r := range m.OwnerReferences {
		if r.Controller {
			o.Owner = strings.Clone(r.UID)
		}
	}

	// One model for both ref shapes: v2's spec.crossplane wins when present.
	refs, comp, rev, policy := s.Spec.ResourceRefs, s.Spec.CompositionRef, s.Spec.CompositionRevisionRef, s.Spec.CompositionUpdatePolicy
	if x := s.Spec.Crossplane; x != nil {
		refs, comp, rev, policy = x.ResourceRefs, x.CompositionRef, x.CompositionRevisionRef, x.CompositionUpdatePolicy
	}
	if role == RoleComposite || role == RoleClaim {
		o.UpdatePolicy = in.S(policy)
	}
	if s.Spec.ResourceRef != nil {
		refs = []Ref{*s.Spec.ResourceRef}
	}
	if len(refs) > 0 {
		o.Refs = make([]Ref, len(refs))
		for i, r := range refs {
			o.Refs[i] = cloneRef(r, in)
		}
	}
	if c := s.Spec.ClaimRef; c != nil {
		r := cloneRef(*c, in)
		o.ClaimRef = &r
	}
	if comp != nil {
		o.Composition = in.S(comp.Name)
	}
	if rev != nil {
		o.Revision = in.S(rev.Name)
	}
	if p := s.Spec.ProviderConfigRef; p != nil {
		o.ProviderConfig, o.ProviderConfigKind = in.S(p.Name), in.S(p.Kind)
	}

	if n := len(s.Status.Conditions); n > 0 {
		o.Conditions = make([]Cond, n)
		for i, c := range s.Status.Conditions {
			msg := c.Message
			if len(msg) > maxMessage {
				msg = msg[:maxMessage]
			}
			o.Conditions[i] = Cond{Type: in.S(c.Type), Status: condStatus(c.Status), Reason: in.S(c.Reason),
				Message: strings.Clone(msg), LastTransition: unix(c.LastTransitionTime)}
		}
	}
	if role == RoleCore {
		o.Core = projectCore(s, in)
	}
	o.derive(in)
	return o
}

func cloneRef(r Ref, in *Interner) Ref {
	return Ref{in.S(r.APIVersion), in.S(r.Kind), in.S(r.Namespace), strings.Clone(r.Name)}
}

func condStatus(s string) int8 {
	switch s {
	case "True":
		return 1
	case "False":
		return 0
	}
	return -1
}

// Unix parses a Kubernetes timestamp; zero means none or unreadable.
func Unix(s string) int64 { return unix(s) }

func unix(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// Interner deduplicates strings that repeat across objects: kinds,
// namespaces, label keys and values, condition types and reasons.
//
// It holds every string it was ever given until Sweep is called, also those
// of objects that are long gone: the value of a label only one object had,
// the text of an error nothing reports any more. Whoever owns the objects
// calls Sweep from time to time, so that what a cluster churns through does
// not add up for as long as the process runs.
type Interner struct {
	mu sync.Mutex
	m  map[string]string
}

func NewInterner() *Interner { return &Interner{m: map[string]string{}} }

// S returns the canonical copy of s.
func (in *Interner) S(s string) string {
	if s == "" {
		return ""
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if v, ok := in.m[s]; ok {
		return v
	}
	v := strings.Clone(s)
	in.m[v] = v
	return v
}

// Len is how many strings are held.
func (in *Interner) Len() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.m)
}

// Sweep forgets every string but those in use. live calls mark for each
// string that is, through Obj.Interned for every object there is. S waits
// while it runs. A string marked by nobody that is in use after all, on an
// object projected but not yet indexed, stays valid; it is only not shared
// with the next object that has it.
func (in *Interner) Sweep(live func(mark func(string))) {
	in.mu.Lock()
	defer in.mu.Unlock()
	kept := make(map[string]string, len(in.m)/2)
	live(func(s string) {
		if v, ok := in.m[s]; ok {
			kept[v] = v
		}
	})
	in.m = kept
}

// Interned calls f for every string of the object that Project took from an
// Interner. It names the same fields as Project, derive and projectCore do.
func (o *Obj) Interned(f func(string)) {
	f(o.APIVersion)
	f(o.Kind)
	f(o.Namespace)
	for _, l := range o.Labels {
		f(l.K)
		f(l.V)
	}
	for _, s := range o.Finalizers {
		f(s)
	}
	ref := func(r *Ref) {
		if r != nil {
			f(r.APIVersion)
			f(r.Kind)
			f(r.Namespace)
		}
	}
	for i := range o.Refs {
		ref(&o.Refs[i])
	}
	ref(o.ClaimRef)
	f(o.UpdatePolicy)
	f(o.Composition)
	f(o.Revision)
	f(o.ProviderConfig)
	f(o.ProviderConfigKind)
	for i := range o.Conditions {
		f(o.Conditions[i].Type)
		f(o.Conditions[i].Reason)
	}
	f(o.ErrorText)
	f(o.ErrorID)
	if c := o.Core; c != nil {
		f(c.Package)
		f(c.DesiredState)
		f(c.Group)
		f(c.Scope)
		f(c.Mode)
		f(c.XRKind)
		f(c.ClaimKind)
		for _, v := range c.Versions {
			f(v)
		}
		ref(c.For)
		for _, st := range c.Functions {
			f(st.Name)
			f(st.Function)
		}
		ref(c.Of)
		ref(c.By)
		f(c.CurrentRevision)
		f(c.ParentPackage)
		f(c.CompositionName)
		for _, w := range c.Owners {
			f(w.Kind)
			f(w.Name)
		}
	}
}
