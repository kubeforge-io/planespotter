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
var Keys = []string{"kind", "group", "ns", "name", "state", "ready", "synced", "role", "error", "composition", "providerconfig", "provider", "label", "text"}

func knownKey(k string) bool {
	for _, x := range Keys {
		if x == k {
			return true
		}
	}
	return false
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
		case !knownKey(key):
			return q, fmt.Errorf("unknown filter %q; known filters are %s", key, strings.Join(Keys, ", "))
		default:
			t.Key, t.Value = key, value
		}
		switch t.Key {
		case "state":
			switch t.Value {
			case "healthy", "unhealthy", "unknown", "deleting":
			default:
				return q, fmt.Errorf("state is one of healthy, unhealthy, unknown, deleting; got %q", t.Value)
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

// String renders the query in canonical form: Parse(q.String()) equals q.
func (q Query) String() string {
	parts := make([]string, len(q.Terms))
	for i, t := range q.Terms {
		p := t.Key + ":" + t.Value
		if t.Key == "text" {
			p = t.Value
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
	case "error":
		return o.ErrorID, true
	case "composition":
		return o.Composition, true
	case "providerconfig":
		return o.ProviderConfig, true
	case "provider":
		return o.Provider, true
	}
	return "", false
}

// IndexedValue puts a filter value in the form Indexed returns.
func IndexedValue(key, value string) string {
	if key == "kind" {
		return strings.ToLower(value)
	}
	return value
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
