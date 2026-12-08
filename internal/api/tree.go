package api

import (
	"net/http"
	"sort"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

const (
	// treeMaxNodes is the largest tree served. A composite with more
	// resources than this is not drawn; the list and its filters still
	// reach every one of them.
	treeMaxNodes = 5000
	// treeWarnAbove is where the UI opens a tree collapsed to its problems.
	treeWarnAbove = 500
)

type condition struct {
	Type           string `json:"type"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	Message        string `json:"message,omitempty"`
	LastTransition int64  `json:"lastTransition,omitempty"`
}

type detail struct {
	row
	Conditions     []condition       `json:"conditions"`
	Labels         map[string]string `json:"labels,omitempty"`
	ExternalName   string            `json:"externalName,omitempty"`
	ProviderConfig string            `json:"providerConfig,omitempty"`
	Composition    string            `json:"composition,omitempty"`
	Revision       string            `json:"revision,omitempty"`
	Finalizers     []string          `json:"finalizers,omitempty"`
	Generation     int64             `json:"generation"`
	Observed       int64             `json:"observedGeneration,omitempty"`
	// Ancestors are what composes or claims this object, nearest first.
	Ancestors []row `json:"ancestors"`
	// Related and Links place the object in Crossplane's model.
	Related         []relation `json:"related"`
	Links           []link     `json:"links"`
	ResourceVersion string     `json:"resourceVersion"`
	Package         string     `json:"package,omitempty"`
}

func toRow(o *semantics.Obj) row {
	r := row{UID: o.UID, Role: o.Role, Category: semantics.Category(o), APIVersion: o.APIVersion, Kind: o.Kind,
		Namespace: o.Namespace, Name: o.Name, State: o.State.String(), Ready: tri(o.Cond("Ready")),
		Synced: tri(o.Cond("Synced")), Summary: o.Summary, Created: o.Created, Paused: o.Paused, Error: o.ErrorID}
	for _, t := range []string{"Ready", "Healthy", "RuntimeHealthy", "RevisionHealthy", "Established", "Resolved", "Synced"} {
		if c := o.Cond(t); c != nil {
			r.Since = c.LastTransition
			break
		}
	}
	return r
}

func conditions(o *semantics.Obj) []condition {
	out := make([]condition, 0, len(o.Conditions))
	for i := range o.Conditions {
		c := &o.Conditions[i]
		out = append(out, condition{c.Type, tri(c), c.Reason, c.Message, c.LastTransition})
	}
	return out
}

func object(ix *index.Index, w http.ResponseWriter, r *http.Request) {
	o, ok := ix.Get(r.PathValue("uid"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such object; it may have been deleted")
		return
	}
	d := detail{row: toRow(o), Conditions: conditions(o), ExternalName: o.ExternalName, ProviderConfig: o.ProviderConfig,
		Composition: o.Composition, Revision: o.Revision, Finalizers: o.Finalizers, Generation: o.Generation,
		Observed: o.ObservedGeneration, Ancestors: []row{}}
	if len(o.Labels) > 0 {
		d.Labels = make(map[string]string, len(o.Labels))
		for _, l := range o.Labels {
			d.Labels[l.K] = l.V
		}
	}
	d.Related, d.Links = relate(ix, o)
	d.ResourceVersion = o.ResourceVersion
	if o.Core != nil {
		d.Package = o.Core.Package
	}
	if d.Related == nil {
		d.Related = []relation{}
	}
	if d.Links == nil {
		d.Links = []link{}
	}
	for _, a := range ix.Ancestors(o.UID) {
		d.Ancestors = append(d.Ancestors, toRow(a))
	}
	writeJSON(w, http.StatusOK, d)
}

// treeNode is a row placed in a tree. Nodes are in depth-first order, so a
// node's parent always comes before it.
type treeNode struct {
	row
	Parent int `json:"parent"`
	// Missing says why a referenced object is not shown; State is then
	// "missing" for an object that should exist and "untracked" otherwise.
	Missing    string      `json:"missing,omitempty"`
	Conditions []condition `json:"conditions,omitempty"`
	// Descendants and Unready count the nodes below this one; Unready are
	// those that are not healthy.
	Descendants int `json:"descendants"`
	Unready     int `json:"unready"`
}

// cause is one reason a composite is not ready, and how many of its
// resources share it. A composite's own conditions mostly say only that it
// is not ready; why is on its parts, often several levels down and the
// same for many of them.
type cause struct {
	// Kind is "error" for a failure that is spelled out, "missing" for a
	// resource that is referenced and does not exist, "silent" for one
	// that is not ready and gives no reason, and "pending" for one that
	// has not reported yet.
	Kind string `json:"kind"`
	// Error names the failure, as the Errors page does, for kind "error".
	Error   string `json:"error,omitempty"`
	Message string `json:"message"`
	Count   int    `json:"count"`
	// First is the first node, in tree order, that this is true of.
	First int `json:"first"`
}

// unexplained reports whether an unhealthy object says only that a
// condition is False, with no message: it is waiting on something else.
func unexplained(o *semantics.Obj) bool {
	for _, c := range o.Conditions {
		if c.Status == 0 && c.Message == "" && o.Summary == c.Type+"=False: "+c.Reason {
			return true
		}
	}
	return o.Summary == ""
}

// causes groups what is wrong below, and at, the root of a tree. Failures
// with a message come first, the most common first, because they are what
// can be acted on; what is merely waiting comes last.
func causes(nodes []index.Node, out []treeNode) []cause {
	byKey := map[string]*cause{}
	var order []string
	add := func(key string, c cause) {
		if have, ok := byKey[key]; ok {
			have.Count++
			return
		}
		c.Count = 1
		byKey[key] = &c
		order = append(order, key)
	}
	for i, n := range nodes {
		o := n.Obj
		switch {
		case n.Missing == index.MissingNotFound:
			add("missing", cause{Kind: "missing", Message: "Referenced by its composite, but it does not exist", First: i})
		case o == nil:
		case o.State == semantics.Unhealthy && !unexplained(o):
			add("error:"+o.ErrorID, cause{Kind: "error", Error: o.ErrorID, Message: o.ErrorText, First: i})
		case out[i].Descendants > 0 || i == 0:
			// A composite that says only "not ready" is so because of
			// its parts, which are counted themselves.
		case o.State == semantics.Unhealthy:
			add("silent", cause{Kind: "silent", Message: "Not ready, and gives no reason: usually waiting on another resource", First: i})
		case o.State == semantics.Unknown:
			add("pending", cause{Kind: "pending", Message: "Has not reported ready yet: still being created, or not reconciled", First: i})
		}
	}
	rank := map[string]int{"error": 0, "missing": 1, "silent": 2, "pending": 3}
	list := make([]cause, 0, len(order))
	for _, k := range order {
		list = append(list, *byKey[k])
	}
	sort.SliceStable(list, func(i, j int) bool {
		if rank[list[i].Kind] != rank[list[j].Kind] {
			return rank[list[i].Kind] < rank[list[j].Kind]
		}
		return list[i].Count > list[j].Count
	})
	return list
}

func tree(ix *index.Index, w http.ResponseWriter, r *http.Request) {
	nodes, more, ok := ix.Tree(r.PathValue("uid"), treeMaxNodes)
	if !ok {
		writeError(w, http.StatusNotFound, "no such object; it may have been deleted")
		return
	}
	out := make([]treeNode, len(nodes))
	for i, n := range nodes {
		t := treeNode{Parent: n.Parent}
		switch {
		case n.Obj != nil:
			t.row = toRow(n.Obj)
			if n.Obj.State != semantics.Healthy {
				// Conditions travel only with nodes that need explaining.
				t.Conditions = conditions(n.Obj)
			}
		case n.Missing == index.MissingNotFound:
			t.row = row{APIVersion: n.Ref.APIVersion, Kind: n.Ref.Kind, Namespace: n.Ref.Namespace, Name: n.Ref.Name,
				State: "missing", Summary: "Referenced by its composite, but it does not exist"}
		default:
			t.row = row{APIVersion: n.Ref.APIVersion, Kind: n.Ref.Kind, Namespace: n.Ref.Namespace, Name: n.Ref.Name, State: "untracked"}
			if n.Missing == index.MissingSecret {
				t.Summary = "Planespotter never reads Secrets"
			} else {
				t.Summary = "This kind is not followed, or may not be read"
			}
		}
		t.Missing = n.Missing
		out[i] = t
	}
	// Children come after parents, so one backwards pass rolls counts up.
	for i := len(out) - 1; i > 0; i-- {
		n, p := &out[i], &out[out[i].Parent]
		p.Descendants += n.Descendants + 1
		p.Unready += n.Unready
		if n.State != "healthy" && n.State != "untracked" && n.State != "inactive" {
			p.Unready++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes": out, "truncated": more, "maxNodes": treeMaxNodes, "warnAbove": treeWarnAbove,
		"causes": causes(nodes, out),
	})
}
