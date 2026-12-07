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
