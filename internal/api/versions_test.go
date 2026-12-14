package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/kube"
)

const deployments = "/apis/apps/v1/deployments"

func askVersions(t *testing.T, c Getter) versionsOut {
	t.Helper()
	s := httptest.NewServer(New(index.New(), c, fstest.MapFS{}, Info{}))
	defer s.Close()
	resp, err := http.Get(s.URL + "/api/v1/versions")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out versionsOut
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil {
		t.Fatalf("status %d", resp.StatusCode)
	}
	return out
}

func deployment(name, labels, containers string) string {
	return `{"metadata": {"name": "` + name + `", "namespace": "crossplane-system", "labels": {` + labels + `}}, "spec": {"template": {"spec": {"containers": [` + containers + `]}}}}`
}

func TestVersions(t *testing.T) {
	f := &fakeAPI{bodies: map[string]string{
		"/version": `{"major": "1", "minor": "33", "gitVersion": "v1.33.1"}`,
		deployments: `{"items": [` + deployment("crossplane", `"app.kubernetes.io/version": "2.0.0"`,
			`{"name": "sidecar", "image": "example.org/proxy:v9"}, {"name": "crossplane", "image": "registry.example.org:5000/crossplane/crossplane:v2.1.3@sha256:abc"}`) + `]}`,
	}}
	s := httptest.NewServer(New(index.New(), f, fstest.MapFS{}, Info{}))
	defer s.Close()
	var out versionsOut
	for range 2 {
		resp, err := http.Get(s.URL + "/api/v1/versions")
		if err != nil {
			t.Fatal(err)
		}
		json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
	}
	if out.Kubernetes.Version != "v1.33.1" || out.Crossplane.Version != "v2.1.3" {
		t.Fatalf("got %+v", out)
	}
	// Asked once each, however often the overview asks, and for the one
	// Deployment only: that is all the chart's role allows.
	want := []string{"/version?", deployments + "?fieldSelector=metadata.name%3Dcrossplane"}
	if len(f.asked) != 2 || f.asked[0] != want[0] || f.asked[1] != want[1] {
		t.Fatalf("asked %q, want %q", f.asked, want)
	}
}

func TestCrossplaneVersionFallsBackToTheChartLabel(t *testing.T) {
	// Pinned by digest alone, the image has no tag to read.
	out := askVersions(t, &fakeAPI{bodies: map[string]string{
		deployments: `{"items": [` + deployment("crossplane", `"app.kubernetes.io/version": "2.0.2"`, `{"name": "crossplane", "image": "xpkg.crossplane.io/crossplane/crossplane@sha256:abc"}`) + `]}`,
	}})
	if out.Crossplane.Version != "v2.0.2" {
		t.Fatalf("got %+v", out.Crossplane)
	}
}

func TestVersionsSayWhyTheyAreNotKnown(t *testing.T) {
	// Not permitted: nothing fails, and each says what stood in the way.
	out := askVersions(t, &fakeAPI{errs: map[string]error{
		"/version":  &kube.StatusError{Code: http.StatusForbidden},
		deployments: &kube.StatusError{Code: http.StatusForbidden},
	}})
	if out.Kubernetes.Version != "" || out.Kubernetes.Why == "" || out.Crossplane.Version != "" || out.Crossplane.Why == "" {
		t.Fatalf("got %+v", out)
	}
	// An API server that ignores the selector must not have another
	// Deployment taken for Crossplane.
	out = askVersions(t, &fakeAPI{bodies: map[string]string{
		"/version":  `{"gitVersion": "v1.33.1"}`,
		deployments: `{"items": [` + deployment("other", "", `{"name": "other", "image": "example.org/other:v1"}`) + `]}`,
	}})
	if out.Kubernetes.Version != "v1.33.1" || out.Crossplane.Version != "" || out.Crossplane.Why == "" {
		t.Fatalf("got %+v", out)
	}
	// Without a client there is nobody to ask.
	if out = askVersions(t, nil); out.Kubernetes.Why == "" || out.Crossplane.Why == "" {
		t.Fatalf("got %+v", out)
	}
}

func TestImageTag(t *testing.T) {
	for image, want := range map[string]string{
		"xpkg.crossplane.io/crossplane/crossplane:v2.1.3": "v2.1.3",
		"localhost:5000/crossplane:v2.0.0-rc.1":           "v2.0.0-rc.1",
		"localhost:5000/crossplane":                       "",
		"crossplane@sha256:abc":                           "",
	} {
		if got := imageTag(image); got != want {
			t.Errorf("imageTag(%q) = %q, want %q", image, got, want)
		}
	}
}
