// Package stub defines the CRD-only "stub provider" used by loadgen and the
// benchmark harness. It has no controller: loadgen writes spec and status
// itself, so the API server holds objects shaped like real Crossplane ones.
package stub

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Domain is the suffix of every API group the stub provider registers.
const Domain = "stub.planespotter.dev"

// Version is the single served version of every stub kind.
const Version = "v1beta1"

// Role says what a kind plays in the Crossplane model.
type Role string

const (
	RoleMR    Role = "managed"
	RoleXR    Role = "composite"
	RoleClaim Role = "claim"
)

// Kind is one stub CRD.
type Kind struct {
	Group      string
	Kind       string
	Plural     string
	Namespaced bool
	Role       Role
	// Legacy marks v1-style kinds: cluster-scoped XRs with spec.resourceRefs
	// and spec.claimRef, and their claims.
	Legacy bool
	// Provider is "aws", "azure" or "gcp" for MRs, empty otherwise.
	Provider string
}

func (k Kind) GVR() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: k.Group, Version: Version, Resource: k.Plural}
}

func (k Kind) APIVersion() string { return k.Group + "/" + Version }

func (k Kind) CRDName() string { return k.Plural + "." + k.Group }

var (
	providers = []string{"aws", "azure", "gcp"}
	services  = []string{"compute", "network", "storage", "iam", "database", "messaging", "dns", "kms", "container", "monitoring"}
	nouns     = []string{"Bucket", "Instance", "Network", "Subnet", "Role", "Queue", "Topic", "Cluster", "Database", "Key",
		"Zone", "Record", "Rule", "Group", "Disk", "Gateway", "Route", "Table", "Function", "Volume"}
	xrNouns = []string{"App", "Database", "Network", "Cluster", "Queue", "Bucket", "Cache", "Registry"}
)

// Catalog is the full set of stub kinds for one harness run.
type Catalog struct {
	// ClusterMRs and NamespacedMRs are v1-style and v2-style (".m." group)
	// managed resource kinds.
	ClusterMRs    []Kind
	NamespacedMRs []Kind
	// XRs are v2 namespaced composites, LegacyXRs are cluster-scoped
	// composites with claims, Claims[i] claims LegacyXRs[i].
	XRs       []Kind
	LegacyXRs []Kind
	Claims    []Kind
	// Parent is the v2 composite used for composites of composites.
	Parent Kind
}

// NewCatalog builds a catalog with mrKinds managed resource kinds, split
// evenly between cluster-scoped groups and namespaced ".m." groups.
func NewCatalog(mrKinds int) Catalog {
	var c Catalog
	half := mrKinds / 2
	gen := func(n int, namespaced bool) []Kind {
		var out []Kind
		for _, noun := range nouns {
			for _, svc := range services {
				for _, p := range providers {
					if len(out) == n {
						return out
					}
					group := fmt.Sprintf("%s.%s.%s", svc, p, Domain)
					if namespaced {
						group = fmt.Sprintf("%s.%s.m.%s", svc, p, Domain)
					}
					out = append(out, Kind{Group: group, Kind: noun, Plural: strings.ToLower(noun) + "s",
						Namespaced: namespaced, Role: RoleMR, Provider: p})
				}
			}
		}
		return out
	}
	c.ClusterMRs = gen(half, false)
	c.NamespacedMRs = gen(mrKinds-half, true)
	for _, n := range xrNouns {
		c.XRs = append(c.XRs, Kind{Group: "platform." + Domain, Kind: "X" + n, Plural: "x" + strings.ToLower(n) + "s",
			Namespaced: true, Role: RoleXR})
	}
	c.Parent = Kind{Group: "platform." + Domain, Kind: "XEnvironment", Plural: "xenvironments", Namespaced: true, Role: RoleXR}
	for _, n := range xrNouns[:3] {
		c.LegacyXRs = append(c.LegacyXRs, Kind{Group: "legacy." + Domain, Kind: "XLegacy" + n, Plural: "xlegacy" + strings.ToLower(n) + "s",
			Role: RoleXR, Legacy: true})
		c.Claims = append(c.Claims, Kind{Group: "legacy." + Domain, Kind: "Legacy" + n, Plural: "legacy" + strings.ToLower(n) + "s",
			Namespaced: true, Role: RoleClaim, Legacy: true})
	}
	return c
}

// All returns every kind in the catalog.
func (c Catalog) All() []Kind {
	var out []Kind
	out = append(out, c.ClusterMRs...)
	out = append(out, c.NamespacedMRs...)
	out = append(out, c.XRs...)
	out = append(out, c.Parent)
	out = append(out, c.LegacyXRs...)
	out = append(out, c.Claims...)
	return out
}

// CRDGVR is the resource for CustomResourceDefinitions.
var CRDGVR = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

// CRD renders the CustomResourceDefinition for a kind. The schema is
// open (preserve-unknown-fields) and the status subresource is enabled, as it
// is on every real Crossplane kind. Categories match what Crossplane sets, so
// Planespotter's discovery can select on them.
func (k Kind) CRD() *unstructured.Unstructured {
	scope := "Cluster"
	if k.Namespaced {
		scope = "Namespaced"
	}
	categories := []any{"crossplane", string(k.Role), "stub"}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata": map[string]any{
			"name":   k.CRDName(),
			"labels": map[string]any{"app.kubernetes.io/managed-by": "planespotter-loadgen"},
		},
		"spec": map[string]any{
			"group": k.Group,
			"scope": scope,
			"names": map[string]any{
				"kind":       k.Kind,
				"listKind":   k.Kind + "List",
				"plural":     k.Plural,
				"singular":   strings.ToLower(k.Kind),
				"categories": categories,
			},
			"versions": []any{map[string]any{
				"name":         Version,
				"served":       true,
				"storage":      true,
				"subresources": map[string]any{"status": map[string]any{}},
				"schema": map[string]any{"openAPIV3Schema": map[string]any{
					"type":                                 "object",
					"x-kubernetes-preserve-unknown-fields": true,
				}},
			}},
		},
	}}
}
