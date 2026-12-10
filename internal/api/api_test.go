package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	s := httptest.NewServer(New(ix, nil, ui, Info{Version: "test"}))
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
	resp, _ = http.Get(s.URL + "/o/some-object?tab=yaml")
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
	s := httptest.NewServer(New(ix, nil, fstest.MapFS{}, Info{}))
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

func TestStreamAnnouncesChanges(t *testing.T) {
	ix := index.New()
	ix.SetKind(index.Kind{ID: "k"})
	s := httptest.NewServer(New(ix, nil, fstest.MapFS{}, Info{}))
	defer s.Close()
	resp, err := http.Get(s.URL + "/api/v1/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	lines := bufio.NewScanner(resp.Body)
	next := func() string {
		for lines.Scan() {
			if v, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				return v
			}
		}
		t.Fatal("stream ended")
		return ""
	}
	first := next()
	ix.Put("k", &semantics.Obj{UID: "a", Name: "a", State: semantics.Unhealthy, ErrorID: "e", ErrorText: "boom"})
	if second := next(); second == first {
		t.Errorf("revision did not change: %s", second)
	}

	var out struct {
		Total    int
		Clusters []struct {
			ID, Message string
			Count       int
		}
	}
	r2, _ := http.Get(s.URL + "/api/v1/errors")
	json.NewDecoder(r2.Body).Decode(&out)
	r2.Body.Close()
	if out.Total != 1 || out.Clusters[0].Message != "boom" || out.Clusters[0].Count != 1 {
		t.Errorf("errors = %+v", out)
	}
}

// The UI's own paths load the application; anything else that is not a
// file does not exist, and says so.
func TestOnlyTheUIsPathsServeTheUI(t *testing.T) {
	s := server(t)
	for path, want := range map[string]int{
		"/": 200, "/resources": 200, "/apis": 200, "/packages": 200, "/errors": 200, "/o/some-uid": 200,
		"/metrics": 404, "/favicon.ico": 404, "/debug/pprof/": 404, "/admin": 404, "/api/v1/nope": 404,
	} {
		resp, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
		if want == 404 && strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
			t.Errorf("GET %s answered with a page", path)
		}
	}
}

// A local instance answers only when addressed as this machine. A page in
// the same browser that points a name of its own at 127.0.0.1 is refused.
func TestLocalOnlyRefusesOtherHosts(t *testing.T) {
	h := LocalOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) }))
	for host, want := range map[string]int{
		"127.0.0.1:8080": 200, "localhost:8080": 200, "localhost": 200, "[::1]:8080": 200,
		"evil.example": 403, "evil.example:8080": 403, "127.0.0.1.evil.example:8080": 403, "": 403,
	} {
		req := httptest.NewRequest("GET", "/api/v1/status", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q = %d, want %d", host, rec.Code, want)
		}
	}
}

// A composite says "not ready"; why is on its parts. The tree groups what
// is wrong below it, what can be acted on first.
func TestTreeSaysWhy(t *testing.T) {
	ix := index.New()
	ix.SetKind(index.Kind{ID: "x/xapps", Group: "x", Kind: "XApp"})
	ix.SetKind(index.Kind{ID: "g/buckets", Group: "g", Kind: "Bucket"})
	in := semantics.NewInterner()
	put := func(kind string, o *semantics.Obj) {
		semantics.Classify(o, kind, o.Role, in) // derives state, message and the name of the failure
		ix.Put(kind, o)
	}
	ref := func(name string) semantics.Ref { return semantics.Ref{APIVersion: "g/v1", Kind: "Bucket", Name: name} }
	xref := func(name string) semantics.Ref { return semantics.Ref{APIVersion: "x/v1", Kind: "XApp", Name: name} }
	notReady := semantics.Cond{Type: "Ready", Status: 0, Reason: "Unavailable"}
	denied := func(id string) []semantics.Cond {
		return []semantics.Cond{{Type: "Synced", Status: 0, Reason: "ReconcileError", Message: "create failed: AccessDenied, RequestID: " + id}, {Type: "Ready", Status: 0, Reason: "Creating"}}
	}
	bucket := func(name string, conds ...semantics.Cond) {
		put("g/buckets", &semantics.Obj{UID: name, APIVersion: "g/v1", Kind: "Bucket", Name: name, Role: semantics.RoleManaged, Conditions: conds})
	}
	// What Crossplane writes on a composite that waits for its parts. It
	// says where to look, and is not itself a cause.
	waits := semantics.Cond{Type: "Ready", Status: 0, Reason: "Creating", Message: "Unready resources: waiting, inner, and 2 more"}
	put("x/xapps", &semantics.Obj{UID: "root", APIVersion: "x/v1", Kind: "XApp", Name: "root", Role: semantics.RoleComposite, Conditions: []semantics.Cond{waits},
		Refs: []semantics.Ref{ref("ok"), ref("waiting"), xref("inner"), ref("gone"), ref("new")}})
	put("x/xapps", &semantics.Obj{UID: "inner", APIVersion: "x/v1", Kind: "XApp", Name: "inner", Role: semantics.RoleComposite, Conditions: []semantics.Cond{notReady},
		Refs: []semantics.Ref{ref("denied-1"), ref("denied-2"), ref("quota")}})
	bucket("ok", semantics.Cond{Type: "Ready", Status: 1})
	bucket("waiting", notReady)
	bucket("denied-1", denied("IJ95552FJSH8ET8D")...)
	bucket("denied-2", denied("QK11872MMZP2AA1C")...)
	bucket("quota", semantics.Cond{Type: "Synced", Status: 0, Reason: "ReconcileError", Message: "observe failed: quota exceeded"})
	bucket("new", semantics.Cond{Type: "Synced", Status: 1})
	// Only once a kind has been read in full is something not in it missing.
	ix.EndSync("x/xapps")
	ix.EndSync("g/buckets")
	s := httptest.NewServer(New(ix, nil, fstest.MapFS{}, Info{}))
	defer s.Close()

	var tree struct {
		Nodes  []struct{ Name string }
		Causes []struct {
			Kind, Error, Message string
			Count, First         int
		}
	}
	resp, _ := http.Get(s.URL + "/api/v1/objects/root/tree")
	json.NewDecoder(resp.Body).Decode(&tree)
	resp.Body.Close()
	var got []string
	for _, c := range tree.Causes {
		got = append(got, fmt.Sprintf("%s x%d first=%s", c.Kind, c.Count, tree.Nodes[c.First].Name))
	}
	// The two denials differ only in their request ID and are one cause.
	// Neither composite is listed: each only says it is not ready.
	want := []string{"error x2 first=denied-1", "error x1 first=quota", "missing x1 first=gone", "silent x1 first=waiting", "pending x1 first=new"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("causes = %q\n        want %q", got, want)
	}
	// Could Crossplane not apply a part, the composite says so itself, and
	// that is a cause: the part may not exist to say it.
	put("x/xapps", &semantics.Obj{UID: "blocked", APIVersion: "x/v1", Kind: "XApp", Name: "blocked", Role: semantics.RoleComposite,
		Conditions: []semantics.Cond{{Type: "Synced", Status: 0, Reason: "ReconcileError", Message: "Unsynced resources: bucket"}, waits}})
	var blocked struct {
		Causes []struct{ Kind, Message string }
	}
	resp, _ = http.Get(s.URL + "/api/v1/objects/blocked/tree")
	json.NewDecoder(resp.Body).Decode(&blocked)
	resp.Body.Close()
	if len(blocked.Causes) != 1 || blocked.Causes[0].Kind != "error" || blocked.Causes[0].Message != "Unsynced resources: bucket" {
		t.Errorf("a composite that could not apply a part: causes = %+v, want its own message as the one error", blocked.Causes)
	}
	if root, _ := ix.Get("root"); root.ErrorID != "" {
		t.Errorf("a composite that waits for its parts is counted as reporting an error: %q", root.ErrorText)
	}
	if c := tree.Causes[0]; c.Error == "" || strings.Contains(c.Message, "IJ95552FJSH8ET8D") {
		t.Errorf("the first cause should be named, and say it without identifiers: %+v", c)
	}
}
