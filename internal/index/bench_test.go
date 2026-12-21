package index

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// BenchmarkQuery measures one list request, total and facets included, over
// 150,000 objects, answered from the bitsets.
func BenchmarkQuery(b *testing.B) {
	const n = 150_000
	r := rand.New(rand.NewSource(1))
	ix := New()
	for k := 0; k < 300; k++ {
		ix.SetKind(Kind{ID: fmt.Sprintf("g/k%d", k), Group: "g", Kind: fmt.Sprintf("Kind%d", k)})
	}
	for i := 0; i < n; i++ {
		k := r.Intn(300)
		o := &semantics.Obj{UID: fmt.Sprintf("u%d", i), APIVersion: "g/v1", Kind: fmt.Sprintf("Kind%d", k), Role: semantics.RoleManaged,
			Namespace: fmt.Sprintf("team-%02d", r.Intn(40)), Name: fmt.Sprintf("res-%06d", i), State: semantics.Healthy,
			Conditions: []semantics.Cond{{Type: "Synced", Status: 1}, {Type: "Ready", Status: 1}},
			Labels:     []semantics.KV{{K: "crossplane.io/composite", V: fmt.Sprintf("x-%d", i/20)}, {K: "team", V: "a"}}}
		if r.Intn(10) == 0 {
			o.State, o.Conditions[1].Status = semantics.Unhealthy, 0
		}
		ix.Put(fmt.Sprintf("g/k%d", k), o)
	}
	for _, s := range []string{"", "state:unhealthy", "kind:Kind7 ns:team-03", "res-0001", "label:team=a -state:healthy"} {
		q, _ := query.Parse(s)
		b.Run(fmt.Sprintf("%q", s), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				ix.Query(q, nil, 100)
			}
		})
	}
	// What a page asks once per line: how many, and how many not ready.
	q, _ := query.Parse("kind:Kind7 ns:team-03")
	b.Run("count", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			ix.Count(q)
		}
	})
}
