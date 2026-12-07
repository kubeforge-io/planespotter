package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

func server(t *testing.T) *httptest.Server {
	ix := index.New()
	ix.SetKind(index.Kind{ID: "g/buckets", Group: "g", Version: "v1", Kind: "Bucket", Resource: "buckets", Role: semantics.RoleManaged})
	ix.BeginSync("g/buckets")
	for _, n := range []string{"a", "b", "c"} {
		ix.Put("g/buckets", &semantics.Obj{UID: n, KindID: "g/buckets", Role: semantics.RoleManaged, Kind: "Bucket", Name: n, State: semantics.Healthy})
	}
	ix.EndSync("g/buckets")
	ix.SetDiscovered()
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}
	s := httptest.NewServer(New(ix, ui, Info{Version: "test"}))
	t.Cleanup(s.Close)
	return s
}

func TestWritesAreRefused(t *testing.T) {
	s := server(t)
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE"} {
		for _, p := range []string{"/", "/api/v1/objects", "/api/v1/anything", "/healthz"} {
			req, _ := http.NewRequest(m, s.URL+p, strings.NewReader("{}"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d, want 405", m, p, resp.StatusCode)
			}
		}
	}
}

func TestObjectsPagesAndHeaders(t *testing.T) {
	s := server(t)
	var names []string
	cursor := ""
	for {
		resp, err := http.Get(s.URL + "/api/v1/objects?q=kind:Bucket&limit=2&cursor=" + cursor)
		if err != nil {
			t.Fatal(err)
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Fatalf("CSP = %q", csp)
		}
		var out struct {
			Total int
			Rows  []struct{ Name, State string }
			Next  string `json:"nextCursor"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if out.Total != 3 {
			t.Fatalf("total = %d", out.Total)
		}
		for _, r := range out.Rows {
			names = append(names, r.Name)
		}
		if cursor = out.Next; cursor == "" {
			break
		}
	}
	if strings.Join(names, "") != "abc" {
		t.Fatalf("rows = %v", names)
	}
}

func TestBadInput(t *testing.T) {
	s := server(t)
	for _, p := range []string{"/api/v1/objects?q=nope:1", "/api/v1/objects?limit=0", "/api/v1/objects?cursor=%21%21"} {
		resp, _ := http.Get(s.URL + p)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("%s = %d, want 400", p, resp.StatusCode)
		}
	}
	resp, _ := http.Get(s.URL + "/api/v1/nope")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unknown endpoint = %d", resp.StatusCode)
	}
	resp, _ = http.Get(s.URL + "/some/deep/link")
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Errorf("deep link = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

func TestObjectAndTree(t *testing.T) {
	ix := index.New()
	ix.SetKind(index.Kind{ID: "x/xapps", Group: "x", Kind: "XApp"})
	ix.SetKind(index.Kind{ID: "g/buckets", Group: "g", Kind: "Bucket"})
	ix.BeginSync("x/xapps")
	ix.BeginSync("g/buckets")
	ix.Put("x/xapps", &semantics.Obj{UID: "x", APIVersion: "x/v1", Kind: "XApp", Name: "app", State: semantics.Unhealthy, Refs: []semantics.Ref{
		{APIVersion: "g/v1", Kind: "Bucket", Name: "ok"}, {APIVersion: "g/v1", Kind: "Bucket", Name: "bad"},
		{APIVersion: "g/v1", Kind: "Bucket", Name: "gone"}, {APIVersion: "v1", Kind: "Secret", Namespace: "n", Name: "s"}}})
	ix.Put("g/buckets", &semantics.Obj{UID: "ok", APIVersion: "g/v1", Kind: "Bucket", Name: "ok", State: semantics.Healthy})
	ix.Put("g/buckets", &semantics.Obj{UID: "bad", APIVersion: "g/v1", Kind: "Bucket", Name: "bad", State: semantics.Unhealthy, Summary: "boom",
		Conditions: []semantics.Cond{{Type: "Ready", Status: 0, Reason: "Unavailable"}}})
	ix.EndSync("x/xapps")
	ix.EndSync("g/buckets")
	s := httptest.NewServer(New(ix, fstest.MapFS{}, Info{}))
	defer s.Close()

	var tree struct {
		Nodes []struct {
			Name, State          string
			Parent               int
			Descendants, Unready int
			Conditions           []struct{ Type, Status string }
		}
	}
	resp, _ := http.Get(s.URL + "/api/v1/objects/x/tree")
	json.NewDecoder(resp.Body).Decode(&tree)
	resp.Body.Close()
	if len(tree.Nodes) != 5 || tree.Nodes[0].Descendants != 4 || tree.Nodes[0].Unready != 2 {
		t.Fatalf("tree = %+v", tree.Nodes)
	}
	states := ""
	for _, n := range tree.Nodes[1:] {
		states += n.State + " "
	}
	if states != "healthy unhealthy missing untracked " {
		t.Errorf("states = %q", states)
	}
	if c := tree.Nodes[2].Conditions; len(c) != 1 || c[0].Status != "False" || tree.Nodes[1].Conditions != nil {
		t.Errorf("conditions travel with unhealthy nodes only: %+v", tree.Nodes)
	}

	var d struct{ Ancestors []struct{ UID string } }
	resp, _ = http.Get(s.URL + "/api/v1/objects/bad")
	json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if len(d.Ancestors) != 1 || d.Ancestors[0].UID != "x" {
		t.Errorf("ancestors = %+v", d.Ancestors)
	}
	resp, _ = http.Get(s.URL + "/api/v1/objects/nope/tree")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unknown object = %d", resp.StatusCode)
	}
}
