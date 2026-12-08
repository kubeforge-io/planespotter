// Package query parses the filter grammar and matches projections against it.
//
//	kind:Bucket ns:team-a state:unhealthy label:env=prod -ready:true web
//
// Terms are ANDed. A key that repeats is ORed with itself. A leading "-"
// negates a term. Bare words match names by substring.
package query

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// Term is one key:value pair.
type Term struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Not   bool   `json:"not,omitempty"`
}

// Query is a parsed filter.
type Query struct {
	Terms []Term `json:"terms"`
}

// Keys are the filter keys the grammar accepts.
// KindInGroup is the key a kind: term takes when its value names the group
// too, as in kind:Bucket.s3.aws.upbound.io, the way kubectl spells it. A
// kind's own name has no dot, so the two spellings cannot be confused.
const KindInGroup = "kind.group"

var Keys = []string{"kind", "group", "ns", "name", "state", "ready", "synced", "category", "role", "error", "composition", "providerconfig", "config", "provider", "label", "text"}

// Aliases are other spellings of a key. A column is headed Namespace, so
// namespace: has to work; ns: is what gets typed.
var Aliases = map[string]string{"namespace": "ns", "type": "category"}

// States and Categories are the values those keys take.
var (
	States     = []string{"healthy", "unhealthy", "unknown", "inactive", "deleting"}
	Categories = []string{semantics.RoleClaim, semantics.RoleComposite, semantics.RoleManaged, semantics.RoleProvider,
		semantics.CategoryPackage, semantics.CategoryAPI, semantics.RoleCore, semantics.RoleComposed}
)

// KeyDoc describes one filter key to someone typing a filter.
type KeyDoc struct {
	Key   string `json:"key"`
	Alias string `json:"alias,omitempty"`
	Doc   string `json:"doc"`
	// Values is set when the key takes one of a few fixed values.
	Values []string `json:"values,omitempty"`
}

// Docs lists the keys worth offering, in the order of the list's columns.
var Docs = []KeyDoc{
	{Key: "state", Doc: "How it is doing", Values: States},
	{Key: "name", Doc: "Part of its name"},
	{Key: "namespace", Alias: "ns", Doc: "Its namespace"},
	{Key: "category", Doc: "What it is in Crossplane", Values: Categories},
	{Key: "kind", Doc: "Its kind, such as Bucket"},
	{Key: "group", Doc: "Its API group"},
	{Key: "ready", Doc: "Its Ready condition", Values: []string{"true", "false", "unknown"}},
	{Key: "synced", Doc: "Its Synced condition", Values: []string{"true", "false", "unknown"}},
	{Key: "provider", Doc: "The provider that reconciles it"},
	{Key: "providerconfig", Doc: "The provider config it uses"},
	{Key: "composition", Doc: "The composition it was made from"},
	{Key: "label", Doc: "A label, as key or key=value"},
}

func oneOf(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Canonical returns the key a spelling stands for, and whether it is one.
func Canonical(k string) (string, bool) {
	if a, ok := Aliases[k]; ok {
		k = a
	}
	return k, oneOf(Keys, k)
}

// Parse reads a filter string. The empty string matches everything.
func Parse(s string) (Query, error) {
	var q Query
	for _, word := range strings.Fields(s) {
		t := Term{}
		if strings.HasPrefix(word, "-") && len(word) > 1 {
			t.Not, word = true, word[1:]
		}
		key, value, ok := strings.Cut(word, ":")
		switch {
		case !ok:
			t.Key, t.Value = "text", word
		case value == "":
			return q, fmt.Errorf("%q has no value", word)
		default:
			k, known := Canonical(key)
			if !known {
				return q, fmt.Errorf("unknown filter %q; known filters are %s", key, strings.Join(Keys, ", "))
			}
			t.Key, t.Value = k, value
			if k == "kind" && strings.Contains(value, ".") {
				t.Key = KindInGroup
			}
		}
		switch t.Key {
		case "state":
			if !oneOf(States, t.Value) {
				return q, fmt.Errorf("state is one of %s; got %q", strings.Join(States, ", "), t.Value)
			}
		case "category":
			if !oneOf(Categories, t.Value) {
				return q, fmt.Errorf("category is one of %s; got %q", strings.Join(Categories, ", "), t.Value)
			}
		case "ready", "synced":
			switch t.Value {
			case "true", "false", "unknown":
			default:
				return q, fmt.Errorf("%s is one of true, false, unknown; got %q", t.Key, t.Value)
			}
		}
		if t.Key == "name" || t.Key == "text" {
			t.Value = strings.ToLower(t.Value) // Kubernetes names are lower case
		}
		q.Terms = append(q.Terms, t)
	}
	return q, nil
}

// Without returns the query less every term of the given keys, and whether
// that took anything out.
func (q Query) Without(keys ...string) (Query, bool) {
	var out Query
	for _, t := range q.Terms {
		if !oneOf(keys, t.Key) {
			out.Terms = append(out.Terms, t)
		}
	}
	return out, len(out.Terms) != len(q.Terms)
}

// String renders the query in canonical form: Parse(q.String()) equals q.
func (q Query) String() string {
	parts := make([]string, len(q.Terms))
	for i, t := range q.Terms {
		p := t.Key + ":" + t.Value
		switch t.Key {
		case "text":
			p = t.Value
		case KindInGroup:
			p = "kind:" + t.Value
		}
		if t.Not {
			p = "-" + p
		}
		parts[i] = p
	}
	return strings.Join(parts, " ")
}

// Matcher is a query compiled for repeated matching.
type Matcher struct {
	// any[key] holds the positive values of one key; an object must match
	// one of them. none holds negated terms; an object must match none.
	keys []string
	any  map[string][]string
	none []Term
}

// Compile prepares a query for matching.
func (q Query) Compile() *Matcher {
	m := &Matcher{any: map[string][]string{}}
	for _, t := range q.Terms {
		if t.Not {
			m.none = append(m.none, t)
			continue
		}
		if _, ok := m.any[t.Key]; !ok {
			m.keys = append(m.keys, t.Key)
		}
		m.any[t.Key] = append(m.any[t.Key], t.Value)
	}
	sort.Strings(m.keys)
	return m
}

// Match reports whether an object satisfies the query.
func (m *Matcher) Match(o *semantics.Obj) bool {
	for _, k := range m.keys {
		ok := false
		for _, v := range m.any[k] {
			if match(o, k, v) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, t := range m.none {
		if match(o, t.Key, t.Value) {
			return false
		}
	}
	return true
}

func tri(c *semantics.Cond) string {
	if c == nil {
		return "unknown"
	}
	switch c.Status {
	case 1:
		return "true"
	case 0:
		return "false"
	}
	return "unknown"
}

// Indexed returns the value an object has for a key that has exactly one
// value per object, in the form filters are compared in. ok is false for
// keys that need a look at the object: name, text and label.
func Indexed(o *semantics.Obj, key string) (value string, ok bool) {
	switch key {
	case "kind":
		return strings.ToLower(o.Kind), true
	case KindInGroup:
		return strings.ToLower(KindWithGroup(o)), true
	case "group":
		g, _, found := strings.Cut(o.APIVersion, "/")
		if !found {
			g = ""
		}
		return g, true
	case "ns":
		return o.Namespace, true
	case "state":
		return o.State.String(), true
	case "ready":
		return tri(o.Cond("Ready")), true
	case "synced":
		return tri(o.Cond("Synced")), true
	case "role":
		return o.Role, true
	case "category":
		return semantics.Category(o), true
	case "error":
		return o.ErrorID, true
	case "composition":
		return o.Composition, true
	case "providerconfig":
		return o.ProviderConfig, true
	case "config":
		// One provider config exactly, where providerconfig: is any of
		// that name. Managed resources have it; so does the config itself.
		return o.Config, true
	case "provider":
		return o.Provider, true
	}
	return "", false
}

// IndexedValue puts a filter value in the form Indexed returns.
func IndexedValue(key, value string) string {
	if key == "kind" || key == KindInGroup {
		return strings.ToLower(value)
	}
	return value
}

// KindWithGroup names an object's kind the way kubectl does when a kind's
// name alone is not enough: Bucket.s3.aws.upbound.io. A kind of the core
// group is its name alone.
func KindWithGroup(o *semantics.Obj) string {
	g, _, found := strings.Cut(o.APIVersion, "/")
	if !found || g == "" {
		return o.Kind
	}
	return o.Kind + "." + g
}

// MatchTerm reports whether an object has the value for the key.
func MatchTerm(o *semantics.Obj, key, value string) bool { return match(o, key, value) }

func match(o *semantics.Obj, key, value string) bool {
	if got, ok := Indexed(o, key); ok {
		return got == IndexedValue(key, value)
	}
	switch key {
	case "name", "text":
		return strings.Contains(o.Name, value) // Parse lower-cased the value
	case "label":
		k, want, hasValue := strings.Cut(value, "=")
		got, ok := o.Label(k)
		return ok && (!hasValue || got == want)
	}
	return false
}
