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
	return state, ""
}
