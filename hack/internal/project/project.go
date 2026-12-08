// Package project is the benchmark's prototype of Planespotter's projection:
// the small, fixed-shape record kept per object instead of the object itself.
// It exists to measure what such a record costs. The product's projection is
// in internal/semantics and has grown since.
package project

import (
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Cond is one condition, reduced to what the UI lists and groups on.
type Cond struct {
	Status         int8 // 1 True, 0 False, -1 Unknown or absent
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

// Obj is the projection of one object.
type Obj struct {
	UID                string
	APIVersion, Kind   string
	Namespace, Name    string
	ResourceVersion    string
	Generation         int64
	ObservedGeneration int64
	Created            int64
	Labels             []KV
	Ready, Synced      Cond
	// Refs are the composed resources of a composite, or the composite of a claim.
	Refs []Ref
	// Owner is the UID of the controlling owner, if any.
	Owner          string
	ExternalName   string
	ProviderConfig string
	Composition    string
	Revision       string
	Finalizers     int
	Deleting       bool
	Paused         bool
	// Stamp is loadgen's write time in unix nanoseconds, used to measure
	// change-to-index latency. It is not part of the product projection.
	Stamp int64
}

// Slim is the subset of an object's JSON that the projection needs. Decoding
// into it lets encoding/json skip spec.forProvider, status.atProvider and
// metadata.managedFields without building them.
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
			UID        string `json:"uid"`
			Controller bool   `json:"controller"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec struct {
		ResourceRefs           []Ref    `json:"resourceRefs"`
		ResourceRef            *Ref     `json:"resourceRef"`
		CompositionRef         *nameRef `json:"compositionRef"`
		CompositionRevisionRef *nameRef `json:"compositionRevisionRef"`
		ProviderConfigRef      *nameRef `json:"providerConfigRef"`
		Crossplane             *struct {
			ResourceRefs           []Ref    `json:"resourceRefs"`
			CompositionRef         *nameRef `json:"compositionRef"`
			CompositionRevisionRef *nameRef `json:"compositionRevisionRef"`
		} `json:"crossplane"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		LoadgenStamp       int64 `json:"loadgenStamp"`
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

func condStatus(s string) int8 {
	switch s {
	case "True":
		return 1
	case "False":
		return 0
	}
	return -1
}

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

const pausedAnnotation = "crossplane.io/paused"

// FromSlim projects a decoded Slim. Strings are cloned through in so that the
// projection does not pin the decode buffer and repeated values share memory.
func FromSlim(s *Slim, in *Interner) Obj {
	m := &s.Metadata
	o := Obj{
		UID: strings.Clone(m.UID), APIVersion: in.S(s.APIVersion), Kind: in.S(s.Kind),
		Namespace: in.S(m.Namespace), Name: strings.Clone(m.Name), ResourceVersion: strings.Clone(m.ResourceVersion),
		Generation: m.Generation, ObservedGeneration: s.Status.ObservedGeneration, Created: unix(m.CreationTimestamp),
		Ready: Cond{Status: -1}, Synced: Cond{Status: -1},
		ExternalName: strings.Clone(m.Annotations["crossplane.io/external-name"]),
		Finalizers:   len(m.Finalizers), Deleting: m.DeletionTimestamp != nil,
		Paused: m.Annotations[pausedAnnotation] == "true", Stamp: s.Status.LoadgenStamp,
	}
	if len(m.Labels) > 0 {
		o.Labels = make([]KV, 0, len(m.Labels))
		for k, v := range m.Labels {
			o.Labels = append(o.Labels, KV{in.S(k), in.S(v)})
		}
	}
	for _, r := range m.OwnerReferences {
		if r.Controller {
			o.Owner = strings.Clone(r.UID)
		}
	}
	refs := s.Spec.ResourceRefs
	comp, rev := s.Spec.CompositionRef, s.Spec.CompositionRevisionRef
	if x := s.Spec.Crossplane; x != nil {
		refs, comp, rev = x.ResourceRefs, x.CompositionRef, x.CompositionRevisionRef
	}
	if s.Spec.ResourceRef != nil {
		refs = []Ref{*s.Spec.ResourceRef}
	}
	if len(refs) > 0 {
		o.Refs = make([]Ref, len(refs))
		for i, r := range refs {
			o.Refs[i] = Ref{in.S(r.APIVersion), in.S(r.Kind), in.S(r.Namespace), strings.Clone(r.Name)}
		}
	}
	if comp != nil {
		o.Composition = in.S(comp.Name)
	}
	if rev != nil {
		o.Revision = in.S(rev.Name)
	}
	if p := s.Spec.ProviderConfigRef; p != nil {
		o.ProviderConfig = in.S(p.Name)
	}
	for _, c := range s.Status.Conditions {
		cond := Cond{Status: condStatus(c.Status), Reason: in.S(c.Reason), Message: strings.Clone(c.Message), LastTransition: unix(c.LastTransitionTime)}
		switch c.Type {
		case "Ready":
			o.Ready = cond
		case "Synced":
			o.Synced = cond
		}
	}
	return o
}

// FromUnstructured projects an object decoded the generic way. It goes through
// the same Slim shape so both paths produce identical records.
func FromUnstructured(u *unstructured.Unstructured, in *Interner) Obj {
	var s Slim
	s.APIVersion, s.Kind = u.GetAPIVersion(), u.GetKind()
	m := &s.Metadata
	m.Name, m.Namespace, m.UID, m.ResourceVersion = u.GetName(), u.GetNamespace(), string(u.GetUID()), u.GetResourceVersion()
	m.Generation = u.GetGeneration()
	m.CreationTimestamp = u.GetCreationTimestamp().UTC().Format(time.RFC3339)
	if u.GetDeletionTimestamp() != nil {
		d := ""
		m.DeletionTimestamp = &d
	}
	m.Labels, m.Annotations, m.Finalizers = u.GetLabels(), u.GetAnnotations(), u.GetFinalizers()
	for _, r := range u.GetOwnerReferences() {
		m.OwnerReferences = append(m.OwnerReferences, struct {
			UID        string `json:"uid"`
			Controller bool   `json:"controller"`
		}{string(r.UID), r.Controller != nil && *r.Controller})
	}
	refs := func(path ...string) []Ref {
		list, _, _ := unstructured.NestedSlice(u.Object, path...)
		var out []Ref
		for _, e := range list {
			if r, ok := e.(map[string]any); ok {
				out = append(out, refOf(r))
			}
		}
		return out
	}
	name := func(path ...string) *nameRef {
		if v, ok, _ := unstructured.NestedString(u.Object, append(path, "name")...); ok {
			return &nameRef{v}
		}
		return nil
	}
	s.Spec.ResourceRefs = refs("spec", "resourceRefs")
	if r, ok, _ := unstructured.NestedMap(u.Object, "spec", "resourceRef"); ok {
		v := refOf(r)
		s.Spec.ResourceRef = &v
	}
	s.Spec.CompositionRef = name("spec", "compositionRef")
	s.Spec.CompositionRevisionRef = name("spec", "compositionRevisionRef")
	s.Spec.ProviderConfigRef = name("spec", "providerConfigRef")
	if _, ok, _ := unstructured.NestedMap(u.Object, "spec", "crossplane"); ok {
		s.Spec.Crossplane = &struct {
			ResourceRefs           []Ref    `json:"resourceRefs"`
			CompositionRef         *nameRef `json:"compositionRef"`
			CompositionRevisionRef *nameRef `json:"compositionRevisionRef"`
		}{refs("spec", "crossplane", "resourceRefs"), name("spec", "crossplane", "compositionRef"), name("spec", "crossplane", "compositionRevisionRef")}
	}
	s.Status.ObservedGeneration, _, _ = unstructured.NestedInt64(u.Object, "status", "observedGeneration")
	s.Status.LoadgenStamp, _, _ = unstructured.NestedInt64(u.Object, "status", "loadgenStamp")
	conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	for _, e := range conds {
		c, ok := e.(map[string]any)
		if !ok {
			continue
		}
		str := func(k string) string { v, _ := c[k].(string); return v }
		s.Status.Conditions = append(s.Status.Conditions, struct {
			Type               string `json:"type"`
			Status             string `json:"status"`
			Reason             string `json:"reason"`
			Message            string `json:"message"`
			LastTransitionTime string `json:"lastTransitionTime"`
		}{str("type"), str("status"), str("reason"), str("message"), str("lastTransitionTime")})
	}
	return FromSlim(&s, in)
}

func refOf(m map[string]any) Ref {
	str := func(k string) string { v, _ := m[k].(string); return v }
	return Ref{str("apiVersion"), str("kind"), str("namespace"), str("name")}
}
