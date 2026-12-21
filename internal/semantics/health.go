package semantics

import "strings"

// Health follows Crossplane's own rules: each kind says how it is doing
// through its own condition types, and a few reasons mean "False on
// purpose". The types and reasons are those of crossplane/crossplane's
// apis/*/conditions.go.

// Condition types that decide health, in the order their messages are
// preferred. Synced comes first: when a resource cannot sync, that message
// is the root cause and Ready=False is its consequence.
var (
	// Claims, composites and managed resources.
	gatesWorkload = []string{"Synced", "Ready"}
	// Provider, Function, Configuration.
	gatesPackage = []string{"Installed", "Healthy"}
	// Their revisions. RuntimeActive is not here: it is False while a
	// provider waits, scaled to zero, for its first activated resource.
	// Healthy is what Crossplane before 1.17 reported on a revision.
	gatesRevision = []string{"RevisionHealthy", "RuntimeHealthy", "Healthy"}
	// The Lock records whether package dependencies resolved.
	gatesLock = []string{"Resolved"}
	// CompositeResourceDefinition and ManagedResourceDefinition. Offered
	// is not here: a definition without a claim offers nothing.
	gatesDefinition = []string{"Established", "Healthy"}
	// Composition revisions and the three kinds of operation.
	gatesPipeline  = []string{"ValidPipeline"}
	gatesOperation = []string{"Synced", "ValidPipeline", "Succeeded", "Scheduling", "Watching"}
	// Anything else of Crossplane's, and kinds this file does not know yet.
	gatesAny = []string{"Synced", "Ready", "Healthy", "Installed", "Established"}
)

// onPurpose are the reasons for a False condition that report a choice, not
// a failure. Inactive ones make the object Inactive; a pause leaves its
// state to the other conditions.
var onPurpose = map[string]State{
	"InactiveManagedResource": Inactive, // a ManagedResourceDefinition nobody activated
	"InactivePackageRevision": Inactive, // a revision that is not the current one
	"ReconcilePaused":         Unknown,  // crossplane.io/paused
	"WatchPaused":             Unknown,
	"SchedulePaused":          Unknown,
}

// Group is the API group of an apiVersion: "s3.aws.upbound.io" for
// "s3.aws.upbound.io/v1beta1", and "" for the core group's "v1".
func Group(apiVersion string) string {
	g, _, ok := strings.Cut(apiVersion, "/")
	if !ok {
		return ""
	}
	return g
}

func gates(o *Obj) []string {
	switch o.Role {
	case RoleCore:
	case RoleComposed, RoleProvider:
		return gatesAny
	default:
		return gatesWorkload
	}
	switch Group(o.APIVersion) {
	case "pkg.crossplane.io":
		switch {
		case strings.HasSuffix(o.Kind, "Revision"):
			return gatesRevision
		case o.Kind == "Lock":
			return gatesLock
		case o.Kind == "Provider" || o.Kind == "Function" || o.Kind == "Configuration":
			return gatesPackage
		}
		return nil // runtime and image configs report nothing
	case "apiextensions.crossplane.io":
		switch o.Kind {
		case "CompositeResourceDefinition", "ManagedResourceDefinition":
			return gatesDefinition
		case "Composition", "CompositionRevision":
			return gatesPipeline
		}
	case "ops.crossplane.io":
		return gatesOperation
	}
	return gatesAny
}

// health derives an object's state and, when unhealthy, the message to show.
func health(o *Obj) (State, string) {
	if o.Deleting {
		return Deleting, ""
	}
	inactive := o.Core != nil && o.Core.DesiredState == "Inactive"
	for _, typ := range gates(o) {
		c := o.Cond(typ)
		if c == nil || c.Status != 0 {
			continue
		}
		if s, ok := onPurpose[c.Reason]; ok {
			inactive = inactive || s == Inactive
			continue
		}
		msg := c.Message
		if msg == "" {
			msg = c.Type + "=False: " + c.Reason
		}
		return Unhealthy, msg
	}
	if inactive {
		return Inactive, ""
	}
	switch o.Role {
	case RoleComposed, RoleCore, RoleProvider:
	default:
		// Nothing is wrong, but only Ready=True says a claim, composite or
		// managed resource is there. Without it the resource is still
		// being created, or nothing has reconciled it yet.
		if c := o.Cond("Ready"); c == nil || c.Status != 1 {
			return Unknown, ""
		}
	}
	// Everything else is well unless it says otherwise. Many kinds report
	// no conditions at all and never will: a Composition, a ProviderConfig,
	// a ConfigMap a composite composes. That they exist is all there is to
	// know.
	return Healthy, ""
}

// Category places an object in Crossplane's model, more finely than its
// role: what Crossplane itself is made of splits into packages, the APIs
// built from them, and the rest.
func Category(o *Obj) string {
	if o.Role != RoleCore {
		return o.Role
	}
	switch Group(o.APIVersion) {
	case "pkg.crossplane.io":
		return CategoryPackage
	case "apiextensions.crossplane.io":
		switch o.Kind {
		case "CompositeResourceDefinition", "Composition", "CompositionRevision", "ManagedResourceDefinition", "ManagedResourceActivationPolicy":
			return CategoryAPI
		}
	}
	return RoleCore
}

// The categories that are not also roles.
const (
	CategoryPackage = "package"
	CategoryAPI     = "api"
)

// sinceOf are the conditions that say how long an object has been as it
// is, the first one present winning. Ready before Synced: a resource that
// stopped syncing an hour ago and stopped being ready a minute ago went
// bad a minute ago, as far as anyone using it is concerned.
var sinceOf = []string{"Ready", "Healthy", "RuntimeHealthy", "RevisionHealthy", "Established", "Resolved", "Synced"}

// Classify records what kind an object is of, and derives its state again,
// because the role decides how an object without conditions is read.
func Classify(o *Obj, kindID, role string, in *Interner) {
	o.KindID, o.Role = kindID, role
	o.derive(in)
}

// derive sets everything that follows from an object's conditions.
func (o *Obj) derive(in *Interner) {
	o.State, o.Summary = health(o)
	o.Since = 0
	for _, t := range sinceOf {
		if c := o.Cond(t); c != nil {
			o.Since = c.LastTransition
			break
		}
	}
	o.ErrorText, o.ErrorID = "", ""
	if o.State == Unhealthy && o.Summary != "" && !PointsAtParts(o.Summary) {
		o.ErrorText = in.S(Normalize(o.Summary, o.Name, o.ExternalName))
		o.ErrorID = in.S(ErrorID(o.ErrorText))
	}
}

// PointsAtParts is true for what a composite says while it waits for what
// it composes: "Unready resources: bucket, role, and 3 more". That names
// where to look, not what is wrong, and what is wrong is on those
// resources. Counted as an error it would be the most common one in any
// cluster with a failure, and explain nothing.
//
// "Unsynced resources: ..." is deliberately not one of these. Crossplane
// writes it when it could not apply a composed resource, which can block
// for good, and the resource may not exist to say so itself.
func PointsAtParts(summary string) bool {
	return strings.HasPrefix(summary, "Unready resources:")
}
