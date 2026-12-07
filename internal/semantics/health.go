package semantics

// gating lists the condition types where False means the object is not
// working, in the order their messages are preferred. Synced comes first:
// when a resource cannot sync, that message is the root cause and Ready=False
// is its consequence.
//
// Ready and Synced cover composites, claims and managed resources. Healthy
// and Installed cover packages and their revisions. Established covers
// definitions.
var gating = []string{"Synced", "Ready", "Healthy", "Installed", "Established"}

// health derives an object's state and, when unhealthy, the message to show.
func health(o *Obj) (State, string) {
	if o.Deleting {
		return Deleting, ""
	}
	state := Unknown
	for _, typ := range gating {
		c := o.Cond(typ)
		if c == nil {
			continue
		}
		switch c.Status {
		case 0:
			msg := c.Message
			if msg == "" {
				msg = c.Type + "=False: " + c.Reason
			}
			return Unhealthy, msg
		case 1:
			state = Healthy
		}
	}
	// Some objects report no conditions at all, and never will: a ConfigMap
	// a composite composes, a Composition, a ProviderConfig. That they exist
	// is all there is to know, so they are not counted as problems. A
	// managed resource, composite or claim without conditions is different:
	// nothing has reconciled it yet.
	if state == Unknown && len(o.Conditions) == 0 {
		switch o.Role {
		case RoleComposed, RoleCore, RoleProvider:
			return Healthy, ""
		}
	}
	return state, ""
}

// Classify records what kind an object is of, and derives its state again,
// because the role decides how an object without conditions is read.
func Classify(o *Obj, kindID, role string, in *Interner) {
	o.KindID, o.Role = kindID, role
	o.derive(in)
}

// derive sets everything that follows from an object's conditions.
func (o *Obj) derive(in *Interner) {
	o.State, o.Summary = health(o)
	o.ErrorText, o.ErrorID = "", ""
	if o.State == Unhealthy && o.Summary != "" {
		o.ErrorText = in.S(Normalize(o.Summary, o.Name, o.ExternalName))
		o.ErrorID = in.S(ErrorID(o.ErrorText))
	}
}
