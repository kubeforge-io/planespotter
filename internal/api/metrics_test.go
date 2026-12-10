package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

func scrape(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("GET /metrics = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// What cannot be applied is what an alert is written for: it has to be
// countable by kind and by namespace, spelled the way the filter spells it.
func TestMetricsCountByKindAndByNamespace(t *testing.T) {
	ix := index.New()
	ix.SetKind(index.Kind{ID: "g/buckets", Group: "g", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged})
	ix.BeginSync("g/buckets")
	put := func(name, ns string, state semantics.State, synced int8) {
		ix.Put("g/buckets", &semantics.Obj{UID: name, KindID: "g/buckets", Role: semantics.RoleManaged, APIVersion: "g/v1", Kind: "Bucket",
			Namespace: ns, Name: name, Provider: "provider-g", State: state,
			Conditions: []semantics.Cond{{Type: "Synced", Status: synced}, {Type: "Ready", Status: 1}}})
	}
	put("a", "team-a", semantics.Healthy, 1)
	put("b", "team-a", semantics.Healthy, 1)
	put("c", "team-b", semantics.Unhealthy, 0)
	ix.EndSync("g/buckets")
	ix.SetDiscovered()
	s := httptest.NewServer(New(ix, nil, nil, Info{Version: "1.2.3", Cluster: `prod "west"`}))
	defer s.Close()

	got := scrape(t, s.URL)
	for _, want := range []string{
		`planespotter_build_info{version="1.2.3",cluster="prod \"west\""} 1`,
		`planespotter_index_ready 1`,
		`planespotter_objects 3`,
		`planespotter_kinds{state="synced"} 1`,
		`# TYPE planespotter_resources gauge`,
		`planespotter_resources{category="managed",group="g",kind="Bucket",provider="provider-g",state="healthy",synced="true",ready="true"} 2`,
		`planespotter_resources{category="managed",group="g",kind="Bucket",provider="provider-g",state="unhealthy",synced="false",ready="true"} 1`,
		`planespotter_namespace_resources{namespace="team-a",category="managed",state="healthy",synced="true",ready="true"} 2`,
		`planespotter_namespace_resources{namespace="team-b",category="managed",state="unhealthy",synced="false",ready="true"} 1`,
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing %s\nin:\n%s", want, got)
		}
	}

	// The page is kept between scrapes, so it has to notice a change.
	put("c", "team-b", semantics.Healthy, 1)
	got = scrape(t, s.URL)
	if strings.Contains(got, `synced="false"`) {
		t.Errorf("a resource that synced is still counted as not synced:\n%s", got)
	}
	if want := `planespotter_namespace_resources{namespace="team-b",category="managed",state="healthy",synced="true",ready="true"} 1`; !strings.Contains(got, want) {
		t.Errorf("missing %s\nin:\n%s", want, got)
	}
}

// Before the first sync is done the counts are partial, and say so.
func TestMetricsSayWhenTheIndexIsNotReady(t *testing.T) {
	s := httptest.NewServer(New(index.New(), nil, nil, Info{}))
	defer s.Close()
	got := scrape(t, s.URL)
	if !strings.Contains(got, "planespotter_index_ready 0\n") || !strings.Contains(got, "planespotter_build_info 1\n") {
		t.Errorf("got:\n%s", got)
	}
}
