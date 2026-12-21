// Package query parses the filter grammar and matches projections against it.
//
//	kind:Bucket ns:team-a state:unhealthy label:env=prod -ready:true web
//
// Terms are ANDed. A key that repeats is ORed with itself. A leading "-"
// negates a term. Bare words match names by substring.
package query

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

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

// KindInGroup is the key a kind: term takes when its value names the group
// too, as in kind:Bucket.s3.aws.upbound.io, the way kubectl spells it. A
// kind's own name has no dot, so the two spellings cannot be confused.
const KindInGroup = "kind.group"

// Keys are the filter keys the grammar accepts.
var Keys = []string{"kind", "group", "ns", "name", "state", "ready", "synced", "category", "role", "error", "composition", "revision", "providerconfig", "config", "provider", "label", "text", "since", "age"}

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
	{Key: "revision", Doc: "The composition revision it is on"},
	{Key: "label", Doc: "A label, as key or key=value"},
	{Key: "since", Doc: "How long it has been in its state: <1h, >7d", Values: []string{"<15m", "<1h", "<24h", ">24h", ">7d"}},
	{Key: "age", Doc: "How long ago it was created: <1h, >30d", Values: []string{"<1h", "<24h", "<7d", ">7d", ">30d"}},
}

// Span is what a since: or age: term asks for: less than, or more than, a
// length of time.
type Span struct {
	More bool
	D    time.Duration
}

// ParseSpan reads <1h, >7d or 30m (which means <30m). Units are s, m, h, d
// and w.
func ParseSpan(v string) (Span, error) {
	var sp Span
	switch {
	case strings.HasPrefix(v, ">"):
		sp.More, v = true, v[1:]
	case strings.HasPrefix(v, "<"):
		v = v[1:]
	}
	if len(v) < 2 {
		return sp, fmt.Errorf("want a time such as <1h or >7d")
	}
	n, err := strconv.ParseFloat(v[:len(v)-1], 64)
	unit, ok := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[v[len(v)-1]]
	if err != nil || !ok || n < 0 {
		return sp, fmt.Errorf("want a time such as <1h or >7d")
	}
	sp.D = time.Duration(n * float64(unit))
	return sp, nil
}

// holds reports whether a moment, as Unix seconds, is within or beyond the
// span, counted back from now. A moment that is not known is neither.
func (sp Span) holds(at int64) bool {
	if at == 0 {
		return false
	}
	ago := time.Since(time.Unix(at, 0))
	if sp.More {
		return ago > sp.D
	}
	return ago <= sp.D
}

// Canonical returns the key a spelling stands for, and whether it is one.
func Canonical(k string) (string, bool) {
	if a, ok := Aliases[k]; ok {
		k = a
	}
	return k, slices.Contains(Keys, k)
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
			if !slices.Contains(States, t.Value) {
				return q, fmt.Errorf("state is one of %s; got %q", strings.Join(States, ", "), t.Value)
			}
		case "since", "age":
			if _, err := ParseSpan(t.Value); err != nil {
				return q, fmt.Errorf("%s:%s: %v", t.Key, t.Value, err)
			}
		case "category":
			if !slices.Contains(Categories, t.Value) {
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
		if !slices.Contains(keys, t.Key) {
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

// Matcher is a query compiled for repeated matching, one object at a time.
// The index answers from bitsets instead; this is the plain reading of the
// grammar that its tests compare it against.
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
		return semantics.Group(o.APIVersion), true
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
	case "revision":
		return o.Revision, true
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

// IsIndexed reports whether a key has exactly one value per object, so
// that Indexed answers for it.
func IsIndexed(key string) bool {
	_, ok := Indexed(&noObj, key)
	return ok
}

var noObj semantics.Obj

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
	g := semantics.Group(o.APIVersion)
	if g == "" {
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
	case "since", "age":
		sp, err := ParseSpan(value)
		if err != nil {
			return false
		}
		if key == "age" {
			return sp.holds(o.Created)
		}
		return sp.holds(o.Since)
	case "label":
		k, want, hasValue := strings.Cut(value, "=")
		got, ok := o.Label(k)
		return ok && (!hasValue || got == want)
	}
	return false
}
