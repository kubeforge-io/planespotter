package index

import (
	"strings"

	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// objKey names an object the way a reference does: without a version,
// because a reference may use any served version of the kind.
type objKey struct{ group, kind, namespace, name string }

func groupOf(apiVersion string) string {
	if i := strings.IndexByte(apiVersion, '/'); i >= 0 {
		return apiVersion[:i]
	}
	return "" // the core group: "v1"
}

func keyOf(o *semantics.Obj) objKey {
	return objKey{groupOf(o.APIVersion), o.Kind, o.Namespace, o.Name}
}

// refKeys are the keys a reference from o may mean. A reference without a
// namespace from a namespaced object points into that object's namespace or
// at a cluster-scoped object; which one is known only once the target is.
func refKeys(o *semantics.Obj, r semantics.Ref) (objKey, objKey) {
	k := objKey{groupOf(r.APIVersion), r.Kind, r.Namespace, r.Name}
	local := k
	if r.Namespace == "" {
		local.namespace = o.Namespace
	}
	return local, k
}

// link and unlink maintain every lookup for one object. Callers hold mu.
func (ix *Index) link(o *semantics.Obj) {
	ix.byUID[o.UID] = o
	ix.byKey[keyOf(o)] = o
	ix.ordered.ReplaceOrInsert(o)
	ix.enter(o)
	for _, r := range o.Refs {
		a, b := refKeys(o, r)
		ix.parents[a], ix.parents[b] = o.UID, o.UID
	}
}

func (ix *Index) unlink(o *semantics.Obj) {
	delete(ix.byUID, o.UID)
	if ix.byKey[keyOf(o)] == o {
		delete(ix.byKey, keyOf(o))
	}
	ix.ordered.Delete(o)
	ix.leave(o)
	for _, r := range o.Refs {
		a, b := refKeys(o, r)
		for _, k := range []objKey{a, b} {
			if ix.parents[k] == o.UID {
				delete(ix.parents, k)
			}
		}
	}
}

func (ix *Index) resolve(from *semantics.Obj, r semantics.Ref) *semantics.Obj {
	a, b := refKeys(from, r)
	if o, ok := ix.byKey[a]; ok {
		return o
	}
	return ix.byKey[b]
}

func (ix *Index) parent(o *semantics.Obj) *semantics.Obj {
	if uid, ok := ix.parents[keyOf(o)]; ok && uid != o.UID {
		return ix.byUID[uid]
	}
	if o.Owner != "" {
		return ix.byUID[o.Owner]
	}
	return nil
}

// Why a referenced object is not in a tree.
const (
	MissingNotFound    = "not-found"    // its kind is followed, and it is not there
	MissingNotFollowed = "not-followed" // its kind is not followed, or cannot be read
	MissingSecret      = "secret"       // Planespotter never reads Secrets
)

// Node is one node of a tree, in depth-first order.
type Node struct {
	Parent  int            // position of the parent in the tree, -1 for the root
	Obj     *semantics.Obj // nil when the reference could not be resolved
	Ref     semantics.Ref  // the reference, when Obj is nil
	Missing string
}

// Tree returns the object and everything it references, transitively, in
// depth-first order, up to max nodes. more reports that the tree is larger.
func (ix *Index) Tree(uid string, max int) (nodes []Node, more bool, ok bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	root, ok := ix.byUID[uid]
	if !ok {
		return nil, false, false
	}
	seen := map[string]bool{}
	var walk func(o *semantics.Obj, parent int)
	walk = func(o *semantics.Obj, parent int) {
		if len(nodes) >= max {
			more = true
			return
		}
		seen[o.UID] = true
		at := len(nodes)
		nodes = append(nodes, Node{Parent: parent, Obj: o})
		for _, r := range o.Refs {
			if r.Name == "" { // a composite lists a resource before it has named it
				continue
			}
			child := ix.resolve(o, r)
			switch {
			case child == nil:
				if len(nodes) >= max {
					more = true
					return
				}
				nodes = append(nodes, Node{Parent: at, Ref: r, Missing: ix.whyMissing(r)})
			case !seen[child.UID]: // a cycle would be a bug in someone's composition; do not follow it
				walk(child, at)
			}
		}
	}
	walk(root, -1)
	return nodes, more, true
}

func (ix *Index) whyMissing(r semantics.Ref) string {
	g := groupOf(r.APIVersion)
	if g == "" && r.Kind == "Secret" {
		return MissingSecret
	}
	for _, e := range ix.kinds {
		if e.Group == g && e.Kind.Kind == r.Kind {
			if e.State == KindSynced {
				return MissingNotFound
			}
			break
		}
	}
	return MissingNotFollowed
}

// Follows reports whether a kind is in the catalog.
func (ix *Index) Follows(group, kind string) bool {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, e := range ix.kinds {
		if e.Group == group && e.Kind.Kind == kind {
			return true
		}
	}
	return false
}

// Ancestors returns what references the object, nearest first: the composite
// that composes it, that composite's own parent or claim, and so on.
func (ix *Index) Ancestors(uid string) []*semantics.Obj {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var out []*semantics.Obj
	seen := map[string]bool{uid: true}
	for o := ix.byUID[uid]; o != nil; {
		o = ix.parent(o)
		if o == nil || seen[o.UID] {
			break
		}
		seen[o.UID] = true
		out = append(out, o)
	}
	return out
}
