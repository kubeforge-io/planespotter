package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// fakeAPI answers GETs from a table and records what was asked.
type fakeAPI struct {
	bodies map[string]string
	errs   map[string]error
	asked  []string
}

func (f *fakeAPI) Get(_ context.Context, path string, q url.Values) (*http.Response, error) {
	f.asked = append(f.asked, path+"?"+q.Encode())
	if err := f.errs[path]; err != nil {
		return nil, err
	}
	body, ok := f.bodies[path]
	if !ok {
		return nil, &kube.StatusError{Code: http.StatusNotFound}
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// platform is a small but complete Crossplane installation: a provider with
// a managed kind and a config, a function, a configuration that installs a
// definition and its composition, one composite, and a usage.
func platform(t *testing.T, c Getter) (*httptest.Server, *index.Index) {
	ix := index.New()
	kinds := []index.Kind{
		{ID: "providers", Group: "pkg.crossplane.io", Version: "v1", Kind: "Provider", Resource: "providers", Role: semantics.RoleCore},
		{ID: "functions", Group: "pkg.crossplane.io", Version: "v1", Kind: "Function", Resource: "functions", Role: semantics.RoleCore},
		{ID: "configurations", Group: "pkg.crossplane.io", Version: "v1", Kind: "Configuration", Resource: "configurations", Role: semantics.RoleCore},
		{ID: "xrds", Group: "apiextensions.crossplane.io", Version: "v2", Kind: "CompositeResourceDefinition", Resource: "compositeresourcedefinitions", Role: semantics.RoleCore},
		{ID: "compositions", Group: "apiextensions.crossplane.io", Version: "v1", Kind: "Composition", Resource: "compositions", Role: semantics.RoleCore},
		{ID: "usages", Group: "protection.crossplane.io", Version: "v1beta1", Kind: "ClusterUsage", Resource: "clusterusages", Role: semantics.RoleCore},
		{ID: "pcs", Group: "aws.example.org", Version: "v1", Kind: "ProviderConfig", Resource: "providerconfigs", Role: semantics.RoleProvider, Package: "provider-aws"},
		{ID: "buckets", Group: "s3.aws.example.org", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged, Package: "provider-aws"},
		{ID: "xdbs", Group: "acme.example.org", Version: "v1", Kind: "XDatabase", Resource: "xdatabases", Role: semantics.RoleComposite},
	}
	owner := []semantics.Owner{{Kind: "Configuration", Name: "platform"}}
	objs := []*semantics.Obj{
		{UID: "p", KindID: "providers", Kind: "Provider", Name: "provider-aws", APIVersion: "pkg.crossplane.io/v1",
			Core: &semantics.Core{Package: "xpkg.example.org/provider-aws:v1"}},
		{UID: "f", KindID: "functions", Kind: "Function", Name: "function-kcl", APIVersion: "pkg.crossplane.io/v1",
			Core: &semantics.Core{Package: "xpkg.example.org/function-kcl:v1"}},
		{UID: "c", KindID: "configurations", Kind: "Configuration", Name: "platform", APIVersion: "pkg.crossplane.io/v1",
			Core: &semantics.Core{Package: "xpkg.example.org/platform:v1"}},
		{UID: "xrd", KindID: "xrds", Kind: "CompositeResourceDefinition", Name: "xdatabases.acme.example.org", APIVersion: "apiextensions.crossplane.io/v2",
			Core: &semantics.Core{Group: "acme.example.org", XRKind: "XDatabase", Scope: "Namespaced", Versions: []string{"v1"}, Owners: owner}},
		{UID: "comp", KindID: "compositions", Kind: "Composition", Name: "xdatabase-aws", APIVersion: "apiextensions.crossplane.io/v1",
			Core: &semantics.Core{For: &semantics.Ref{APIVersion: "acme.example.org/v1", Kind: "XDatabase"}, Mode: "Pipeline",
				Functions: []semantics.Step{{Name: "render", Function: "function-kcl"}}, Owners: owner}},
		{UID: "pc", KindID: "pcs", Kind: "ProviderConfig", Name: "default", APIVersion: "aws.example.org/v1", Provider: "provider-aws"},
		{UID: "b1", KindID: "buckets", Kind: "Bucket", Name: "logs", APIVersion: "s3.aws.example.org/v1", Provider: "provider-aws", ProviderConfig: "default"},
		{UID: "b2", KindID: "buckets", Kind: "Bucket", Name: "replica", APIVersion: "s3.aws.example.org/v1", Provider: "provider-aws", ProviderConfig: "gone", State: semantics.Unhealthy},
		{UID: "x", KindID: "xdbs", Kind: "XDatabase", Name: "orders", Namespace: "team-a", APIVersion: "acme.example.org/v1", Composition: "xdatabase-aws"},
		{UID: "u", KindID: "usages", Kind: "ClusterUsage", Name: "keep-logs", APIVersion: "protection.crossplane.io/v1beta1",
			Core: &semantics.Core{Reason: "replica reads from logs",
				Of: &semantics.Ref{APIVersion: "s3.aws.example.org/v1", Kind: "Bucket", Name: "logs"},
				By: &semantics.Ref{APIVersion: "s3.aws.example.org/v1", Kind: "Bucket", Name: "replica"}}},
	}
	for _, k := range kinds {
		ix.SetKind(k)
		ix.BeginSync(k.ID)
	}
	for _, o := range objs {
		k, _ := ix.KindByID(o.KindID)
		o.Role = k.Role
		if o.State == semantics.Unknown {
			o.State = semantics.Healthy
		}
		ix.Put(o.KindID, o)
	}
	for _, k := range kinds {
		ix.EndSync(k.ID)
	}
	ix.SetDiscovered()
	s := httptest.NewServer(New(ix, c, fstest.MapFS{"index.html": {Data: []byte("x")}}, Info{}))
	t.Cleanup(s.Close)
	return s, ix
}

func get(t *testing.T, url string, into any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	return resp.StatusCode
}

// relations returns "label=name" for each relation and "label=total/unready"
// for each link of an object.
func relations(t *testing.T, s *httptest.Server, uid string) []string {
	t.Helper()
	var d struct {
		Related []struct {
			Label  string
			Text   string
			Object *struct{ Kind, Name string }
		}
		Links []struct {
			Label          string
			Total, Unready int
		}
	}
	if code := get(t, s.URL+"/api/v1/objects/"+uid, &d); code != 200 {
		t.Fatalf("detail %s = %d", uid, code)
	}
	var out []string
	for _, r := range d.Related {
		if r.Object != nil {
			out = append(out, r.Label+"="+r.Object.Kind+"/"+r.Object.Name)
		} else {
			out = append(out, r.Label+"="+r.Text)
		}
	}
	for _, l := range d.Links {
		out = append(out, l.Label+"="+string(rune('0'+l.Total))+"/"+string(rune('0'+l.Unready)))
	}
	return out
}

func TestRelationsFollowCrossplane(t *testing.T) {
	s, _ := platform(t, nil)
	want := map[string][]string{
		// A managed resource: who installed its kind, what it authenticates with, what protects it.
		"b1": {"Provider=Provider/provider-aws", "Provider config=ProviderConfig/default", "In use: protected by usage=ClusterUsage/keep-logs"},
		// A config that is named but does not exist is said to be missing.
		"b2": {"Provider=Provider/provider-aws", "Provider config=gone"},
		// A composite: its definition and the composition that rendered it.
		"x": {"Defined by=CompositeResourceDefinition/xdatabases.acme.example.org", "Composition=Composition/xdatabase-aws"},
		// A composition: what it renders, its pipeline, who installed it.
		"comp": {"Renders=CompositeResourceDefinition/xdatabases.acme.example.org", "Pipeline step: render=Function/function-kcl",
			"Installed by=Configuration/platform", "Composites rendered from it=1/0"},
		"xrd": {"Composition=Composition/xdatabase-aws", "Installed by=Configuration/platform", "XDatabase composites=1/0"},
		"f":   {"Used by composition=Composition/xdatabase-aws"},
		"c":   {"Installs=CompositeResourceDefinition/xdatabases.acme.example.org", "Installs=Composition/xdatabase-aws"},
		"p":   {"Managed resources=2/1", "Provider configs=1/0"},
		"pc":  {"Provider=Provider/provider-aws", "Managed resources using this config=1/0"},
		"u":   {"Protects=Bucket/logs", "On behalf of=Bucket/replica", "Reason=replica reads from logs"},
	}
	for uid, w := range want {
		got := strings.Join(relations(t, s, uid), "\n")
		for _, line := range w {
			if !strings.Contains("\n"+got+"\n", "\n"+line+"\n") {
				t.Errorf("%s: missing %q in\n%s", uid, line, got)
			}
		}
	}
}

func TestPackagesApisOverview(t *testing.T) {
	s, _ := platform(t, nil)

	var pk struct {
		Packages []struct {
			Kind, Name   string
			Kinds        int
			Managed      struct{ Total, Unready int }
			Compositions int
		}
	}
	get(t, s.URL+"/api/v1/packages", &pk)
	if len(pk.Packages) != 3 {
		t.Fatalf("packages = %+v", pk.Packages)
	}
	for _, p := range pk.Packages {
		switch p.Kind {
		case "Provider":
			if p.Kinds != 2 || p.Managed.Total != 2 || p.Managed.Unready != 1 {
				t.Errorf("provider = %+v", p)
			}
		case "Function":
			if p.Compositions != 1 {
				t.Errorf("function = %+v", p)
			}
		}
	}

	var ap struct {
		Apis []struct {
			XRKind, Group, InstalledBy string
			Compositions               []struct{ Name string }
			Composites                 struct{ Total int }
		}
	}
	get(t, s.URL+"/api/v1/apis", &ap)
	if len(ap.Apis) != 1 || ap.Apis[0].XRKind != "XDatabase" || len(ap.Apis[0].Compositions) != 1 ||
		ap.Apis[0].Composites.Total != 1 || ap.Apis[0].InstalledBy != "platform" {
		t.Errorf("apis = %+v", ap.Apis)
	}

	var ov struct {
		Platform, Workload []struct {
			Label          string
			Total, Unready int
		}
	}
	get(t, s.URL+"/api/v1/overview", &ov)
	seen := map[string]int{}
	for _, l := range append(ov.Platform, ov.Workload...) {
		seen[l.Label] = l.Total
	}
	for label, n := range map[string]int{"Providers": 1, "Compositions": 1, "Provider configs": 1, "Usages": 1, "Managed resources": 2, "Composites": 1} {
		if seen[label] != n {
			t.Errorf("overview %s = %d, want %d", label, seen[label], n)
		}
	}
	if _, ok := seen["Operations"]; ok {
		t.Error("overview lists Operations though the cluster has none")
	}
	// The replica bucket names a provider config that does not exist.
	var miss struct {
		Missing []struct {
			What, Name, Detail string
			Count              int
		}
	}
	get(t, s.URL+"/api/v1/overview", &miss)
	if len(miss.Missing) != 1 || miss.Missing[0].What != "Provider config" || miss.Missing[0].Name != "gone" || miss.Missing[0].Count != 1 {
		t.Errorf("missing = %+v", miss.Missing)
	}
}

func TestYAML(t *testing.T) {
	const path = "/apis/s3.aws.example.org/v1/buckets/logs"
	api := &fakeAPI{bodies: map[string]string{path: `{
		"status": {"atProvider": {"size": 12345678901234567890}},
		"spec": {"forProvider": {"region": "eu-west-1"}},
		"kind": "Bucket", "apiVersion": "s3.aws.example.org/v1",
		"metadata": {"name": "logs", "uid": "b1", "resourceVersion": "42",
			"managedFields": [{"manager": "crossplane"}],
			"annotations": {"kubectl.kubernetes.io/last-applied-configuration": "{\"password\":\"hunter2\"}"}}}`}}
	s, ix := platform(t, api)

	var out struct {
		YAML, ResourceVersion, Command string
		Hidden                         []string
	}
	if code := get(t, s.URL+"/api/v1/objects/b1/yaml", &out); code != 200 {
		t.Fatalf("yaml = %d", code)
	}
	if !strings.HasPrefix(out.YAML, "apiVersion: s3.aws.example.org/v1\nkind: Bucket\nmetadata:") ||
		strings.Index(out.YAML, "\nspec:") > strings.Index(out.YAML, "\nstatus:") {
		t.Errorf("keys are not in manifest order:\n%s", out.YAML)
	}
	for _, no := range []string{"managedFields", "last-applied", "hunter2", "annotations"} {
		if strings.Contains(out.YAML, no) {
			t.Errorf("YAML contains %q:\n%s", no, out.YAML)
		}
	}
	if !strings.Contains(out.YAML, "size: 12345678901234567890") {
		t.Errorf("large number was not kept exactly:\n%s", out.YAML)
	}
	if len(out.Hidden) != 2 || out.ResourceVersion != "42" || out.Command != "kubectl get buckets.s3.aws.example.org logs -o yaml" {
		t.Errorf("hidden = %v, resourceVersion = %q, command = %q", out.Hidden, out.ResourceVersion, out.Command)
	}

	// Namespaced objects are asked for in their namespace.
	var e struct{ Error string }
	if code := get(t, s.URL+"/api/v1/objects/x/yaml", &e); code != 404 {
		t.Errorf("deleted object = %d, want 404", code)
	}
	if last := api.asked[len(api.asked)-1]; last != "/apis/acme.example.org/v1/namespaces/team-a/xdatabases/orders?" {
		t.Errorf("asked %q", last)
	}

	// Same name, other UID: the object was replaced, and is not shown as this one.
	api.bodies["/apis/s3.aws.example.org/v1/buckets/replica"] = `{"metadata": {"name": "replica", "uid": "someone-else"}}`
	if code := get(t, s.URL+"/api/v1/objects/b2/yaml", &e); code != 404 || !strings.Contains(e.Error, "another") {
		t.Errorf("replaced object = %d %q", code, e.Error)
	}

	// The client's refusal to read a Secret reaches the user as a refusal.
	api.errs = map[string]error{path: kube.ErrSecret}
	if code := get(t, s.URL+"/api/v1/objects/b1/yaml", &e); code != 403 {
		t.Errorf("secret = %d, want 403", code)
	}
	if code := get(t, s.URL+"/api/v1/objects/nope/yaml", &e); code != 404 {
		t.Errorf("unknown uid = %d", code)
	}
	_ = ix
}

func TestEvents(t *testing.T) {
	api := &fakeAPI{bodies: map[string]string{"/api/v1/namespaces/default/events": `{"items": [
		{"type": "Normal", "reason": "Created", "message": "old", "lastTimestamp": "2026-01-01T10:00:00Z", "source": {"component": "provider-aws"}},
		{"type": "Warning", "reason": "CannotObserve", "message": "new", "count": 7, "lastTimestamp": "2026-01-01T11:00:00Z", "reportingComponent": "managed/bucket"}]}`}}
	s, _ := platform(t, api)
	var out struct {
		Events []struct {
			Type, Reason, Source string
			Count                int
		}
		Unavailable string
	}
	if code := get(t, s.URL+"/api/v1/objects/b1/events", &out); code != 200 {
		t.Fatalf("events = %d", code)
	}
	if len(out.Events) != 2 || out.Events[0].Reason != "CannotObserve" || out.Events[0].Count != 7 ||
		out.Events[0].Source != "managed/bucket" || out.Events[1].Count != 1 {
		t.Errorf("events = %+v", out.Events)
	}
	// Asked in one namespace, never across the cluster: "default" for a
	// cluster-scoped object, its own for a namespaced one.
	if got := api.asked[0]; !strings.HasPrefix(got, "/api/v1/namespaces/default/events?") || !strings.Contains(got, "fieldSelector=involvedObject.uid%3Db1") {
		t.Errorf("asked %q", got)
	}
	get(t, s.URL+"/api/v1/objects/x/events", &struct{}{})
	if got := api.asked[len(api.asked)-1]; !strings.HasPrefix(got, "/api/v1/namespaces/team-a/events?") {
		t.Errorf("for a namespaced object asked %q", got)
	}

	// Without the permission the page still works, and says why it is empty.
	api.errs = map[string]error{"/api/v1/namespaces/default/events": &kube.StatusError{Code: http.StatusForbidden}}
	out.Events = nil
	if code := get(t, s.URL+"/api/v1/objects/b1/events", &out); code != 200 || out.Unavailable == "" || len(out.Events) != 0 {
		t.Errorf("forbidden events = %d %+v", code, out)
	}
}

func TestSuggest(t *testing.T) {
	s, _ := platform(t, nil)
	var keys struct {
		Keys []struct {
			Key, Alias string
			Values     []string
		}
	}
	get(t, s.URL+"/api/v1/suggest", &keys)
	found := map[string]string{}
	for _, k := range keys.Keys {
		found[k.Key] = k.Alias
	}
	if a, ok := found["namespace"]; !ok || a != "ns" || len(keys.Keys) < 8 {
		t.Errorf("keys = %+v", keys.Keys)
	}
	var vals struct{ Values []struct{ Value string } }
	get(t, s.URL+"/api/v1/suggest?key=kind&v=prov&q=category:package", &vals)
	if len(vals.Values) == 0 || vals.Values[0].Value != "Provider" {
		t.Errorf("kinds of packages starting with prov = %+v", vals.Values)
	}
	// namespace: is ns:, and a half-typed rest of the filter is not an error.
	get(t, s.URL+"/api/v1/suggest?key=namespace&q=kind:", &vals)
	if resp, _ := http.Get(s.URL + "/api/v1/suggest?key=nope"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown key: %d", resp.StatusCode)
	}
}

func TestPipeline(t *testing.T) {
	const path = "/apis/apiextensions.crossplane.io/v1/compositions/xdatabase-aws"
	api := &fakeAPI{bodies: map[string]string{path: `{
		"apiVersion": "apiextensions.crossplane.io/v1", "kind": "Composition", "metadata": {"name": "xdatabase-aws", "uid": "comp"},
		"spec": {"mode": "Pipeline", "pipeline": [
			{"step": "render", "functionRef": {"name": "function-kcl"}, "input": {"apiVersion": "krm.kcl.dev/v1alpha1", "kind": "KCLInput", "spec": {"source": "items = []"}},
			 "credentials": [{"name": "registry", "source": "Secret", "secretRef": {"namespace": "crossplane-system", "name": "pull"}}]},
			{"step": "ready", "functionRef": {"name": "function-gone"}}]}}`}}
	s, _ := platform(t, api)
	var out struct {
		Mode  string
		Steps []struct {
			Name, Function, Input string
			Object                *struct{ UID, Kind string }
			Credentials           []string
		}
	}
	if code := get(t, s.URL+"/api/v1/objects/comp/pipeline", &out); code != 200 {
		t.Fatalf("pipeline = %d", code)
	}
	if out.Mode != "Pipeline" || len(out.Steps) != 2 {
		t.Fatalf("pipeline = %+v", out)
	}
	a, b := out.Steps[0], out.Steps[1]
	if a.Name != "render" || a.Function != "function-kcl" || a.Object == nil || a.Object.Kind != "Function" ||
		!strings.Contains(a.Input, "kind: KCLInput") || len(a.Credentials) != 1 || a.Credentials[0] != "registry" {
		t.Errorf("first step = %+v", a)
	}
	// A step may name a function that is not installed: that is the finding.
	if b.Function != "function-gone" || b.Object != nil || b.Input != "" {
		t.Errorf("second step = %+v", b)
	}
	// The Secret a step's credentials point at is named in the object, and never asked for.
	for _, asked := range api.asked {
		if strings.Contains(asked, "secrets") {
			t.Errorf("asked the API server for %s", asked)
		}
	}
}

// After a composition changes, the question is which composites moved to
// the new revision and which did not.
func TestCompositionRevisions(t *testing.T) {
	ix := index.New()
	for _, k := range []index.Kind{
		{ID: "compositions", Group: "apiextensions.crossplane.io", Kind: "Composition", Role: semantics.RoleCore},
		{ID: "revisions", Group: "apiextensions.crossplane.io", Kind: "CompositionRevision", Role: semantics.RoleCore},
		{ID: "functions", Group: "pkg.crossplane.io", Kind: "Function", Role: semantics.RoleCore},
		{ID: "xdbs", Group: "acme.example.org", Kind: "XDatabase", Role: semantics.RoleComposite},
	} {
		ix.SetKind(k)
		ix.BeginSync(k.ID)
	}
	// Everything but revisions has been read in full; see the end.
	read := func(ids ...string) {
		for _, id := range ids {
			ix.EndSync(id)
		}
	}
	const av = "apiextensions.crossplane.io/v1"
	ix.Put("compositions", &semantics.Obj{UID: "comp", APIVersion: av, Kind: "Composition", Name: "db", Role: semantics.RoleCore, State: semantics.Healthy, Core: &semantics.Core{}})
	for n, name := range []string{"db-aaa", "db-bbb"} {
		ix.Put("revisions", &semantics.Obj{UID: name, APIVersion: av, Kind: "CompositionRevision", Name: name, Role: semantics.RoleCore, State: semantics.Healthy,
			Core: &semantics.Core{CompositionName: "db", Revision: int64(n + 1)}})
	}
	xr := func(uid, rev, policy string, st semantics.State) {
		ix.Put("xdbs", &semantics.Obj{UID: uid, APIVersion: "acme.example.org/v1", Kind: "XDatabase", Name: uid, Role: semantics.RoleComposite, State: st,
			Composition: "db", Revision: rev, UpdatePolicy: policy})
	}
	xr("moved-1", "db-bbb", "", semantics.Healthy)
	xr("moved-2", "db-bbb", "", semantics.Unhealthy)
	xr("behind", "db-aaa", "", semantics.Healthy)
	xr("pinned", "db-aaa", "Manual", semantics.Healthy)
	xr("lost", "db-000", "", semantics.Healthy)
	ix.SetDiscovered()
	s := httptest.NewServer(New(ix, nil, fstest.MapFS{}, Info{}))
	defer s.Close()

	// While a kind is still being listed, what is not found in it may
	// well exist: nothing is called missing yet.
	read("compositions", "functions", "xdbs")
	var early struct{ Missing []struct{ What string } }
	get(t, s.URL+"/api/v1/overview", &early)
	for _, m := range early.Missing {
		if m.What == "Composition revision" {
			t.Errorf("a revision is called missing before revisions were read: %+v", early.Missing)
		}
	}
	read("revisions")

	has := func(uid string, lines ...string) {
		t.Helper()
		got := "\n" + strings.Join(relations(t, s, uid), "\n") + "\n"
		for _, l := range lines {
			if !strings.Contains(got, "\n"+l+"\n") {
				t.Errorf("%s: missing %q in%s", uid, l, got)
			}
		}
	}
	// The composition: its composites by revision, the current one first.
	has("comp", "Composites rendered from it=5/1",
		"On db-bbb, the current revision=2/1", "On db-aaa, an older revision=2/0", "On db-000, a revision that no longer exists=1/0")
	has("db-aaa", "Composites on this revision=2/0")

	// A composite says whether it is on the current revision, and whether it will move.
	note := func(uid string) string {
		var d struct {
			UpdatePolicy string
			Related      []struct{ Label, Note string }
		}
		get(t, s.URL+"/api/v1/objects/"+uid, &d)
		for _, r := range d.Related {
			if r.Label == "Composition revision" {
				return r.Note
			}
		}
		return ""
	}
	for uid, want := range map[string]string{
		"moved-1": "the current one",
		"behind":  "not the current one, db-bbb",
		"pinned":  "not the current one, db-bbb; it stays until it is moved by hand",
		"lost":    "not the current one, db-bbb (not found)",
	} {
		if got := note(uid); got != want {
			t.Errorf("%s: %q, want %q", uid, got, want)
		}
	}

	// What is pointed at and does not exist is added up for the overview.
	xr("orphan", "db-bbb", "", semantics.Unhealthy)
	orphan, _ := ix.Get("orphan")
	orphan.Composition = "nope" // set after Put would not reindex: put it again
	ix.Put("xdbs", orphan)
	comp, _ := ix.Get("comp")
	comp.Core.Functions = []semantics.Step{{Name: "render", Function: "function-gone"}}
	var ov struct {
		Missing []struct {
			What, Name, Query, By, UID string
			Count, Unready             int
		}
	}
	get(t, s.URL+"/api/v1/overview", &ov)
	got := []string{}
	for _, m := range ov.Missing {
		got = append(got, fmt.Sprintf("%s %s x%d by %s", m.What, m.Name, m.Count, m.By))
	}
	want := []string{"Composition nope x1 by composites", "Composition revision db-000 x1 by composites", "Function function-gone x1 by compositions"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %q\n       want %q", got, want)
	}
	if ov.Missing[2].UID != "comp" || ov.Missing[0].Query != "composition:nope" || ov.Missing[0].Unready != 1 {
		t.Errorf("missing = %+v", ov.Missing)
	}

	// And the list can be cut by revision.
	var page struct {
		Total  int
		Facets map[string]map[string]int
	}
	get(t, s.URL+"/api/v1/objects?q=composition:db+revision:db-aaa", &page)
	if page.Total != 2 || page.Facets["revision"]["db-bbb"] != 3 {
		t.Errorf("revision:db-aaa selects %d; revision facet %v", page.Total, page.Facets["revision"])
	}
}
