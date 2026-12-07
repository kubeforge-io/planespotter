package main

import (
	"math/rand"
	"testing"
	"time"

	"github.com/kubeforge-io/planespotter/hack/internal/stub"
)

// Two errors of the same class differ only in identifiers, so they must
// normalize to the same text, and different classes must stay apart.
func TestNormalizeCollapsesIdentifiers(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	seen := map[string]int{}
	for class := 0; class < stub.ErrorClasses; class++ {
		first := normalize(stub.ErrorMessage(r, class, time.Unix(1_800_000_000, 0)))
		for i := 0; i < 200; i++ {
			got := normalize(stub.ErrorMessage(r, class, time.Unix(1_800_000_000+int64(i)*61, 123456789)))
			if got != first {
				t.Fatalf("class %d normalizes two ways:\n %s\n %s", class, first, got)
			}
		}
		seen[first]++
	}
	if len(seen) != stub.ErrorClasses {
		t.Errorf("%d classes normalized to %d texts", stub.ErrorClasses, len(seen))
	}
}
