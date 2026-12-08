package query

import (
	"testing"

	"github.com/kubeforge-io/planespotter/internal/semantics"
)

func obj(kind, ns, name string, state semantics.State, labels ...semantics.KV) *semantics.Obj {
	o := &semantics.Obj{APIVersion: "s3.aws.upbound.io/v1beta1", Kind: kind, Namespace: ns, Name: name, State: state, Role: "managed", Labels: labels}
	if state == semantics.Unhealthy {
		o.Conditions = []semantics.Cond{{Type: "Ready", Status: 0}, {Type: "Synced", Status: 1}}
	}
	return o
}

func TestMatch(t *testing.T) {
	prod := semantics.KV{K: "env", V: "prod"}
	a := obj("Bucket", "team-a", "web-assets", semantics.Unhealthy, prod)
	b := obj("Queue", "team-b", "jobs", semantics.Healthy)
	for q, want := range map[string][2]bool{
		"":                              {true, true},
		"kind:bucket":                   {true, false},
		"kind:Bucket kind:Queue":        {true, true},
		"ns:team-a state:unhealthy":     {true, false},
		"-ns:team-a":                    {false, true},
		"label:env=prod":                {true, false},
		"label:env":                     {true, false},
		"label:env=dev":                 {false, false},
		"ready:false":                   {true, false},
		"ready:unknown":                 {false, true},
		"WEB":                           {true, false},
		"group:s3.aws.upbound.io":       {true, true},
		"role:managed -state:unhealthy": {false, true},
	} {
		parsed, err := Parse(q)
		if err != nil {
			t.Errorf("%q: %v", q, err)
			continue
		}
		m := parsed.Compile()
		if got := [2]bool{m.Match(a), m.Match(b)}; got != want {
			t.Errorf("%q: got %v, want %v", q, got, want)
		}
		if again, _ := Parse(parsed.String()); again.String() != parsed.String() {
			t.Errorf("%q does not round-trip: %q", q, parsed.String())
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, q := range []string{"colour:red", "kind:", "state:broken", "ready:maybe"} {
		if _, err := Parse(q); err == nil {
			t.Errorf("%q: expected an error", q)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"", "kind:Bucket ns:team-a", "-state:healthy web", "label:a=b=c", ":::", "-", "--x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q, err := Parse(s)
		if err != nil {
			return
		}
		again, err := Parse(q.String())
		if err != nil || again.String() != q.String() {
			t.Fatalf("%q parsed to %q, which does not parse back: %v", s, q.String(), err)
		}
		q.Compile().Match(&semantics.Obj{})
	})
}
