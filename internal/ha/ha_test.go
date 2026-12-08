package ha

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func elector(self string) *Elector {
	e := &Elector{opts: Options{Address: self}}
	e.leader.Store("")
	e.proxy = &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: "http", Host: e.leader.Load().(string)})
		r.Out.Header.Set(forwardedHeader, "1")
	}}
	return e
}

func do(t *testing.T, h http.Handler, method, path string, hdr ...string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if len(hdr) == 2 {
		req.Header.Set(hdr[0], hdr[1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

func TestStandbyForwardsReadsOnly(t *testing.T) {
	leader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get(forwardedHeader) == "" {
			t.Errorf("leader got %s, forwarded=%q", r.Method, r.Header.Get(forwardedHeader))
		}
		w.Write([]byte("leader:" + r.URL.RequestURI()))
	}))
	defer leader.Close()
	local := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("local")) })

	e := elector("10.0.0.2:8080")
	h := e.Handler(local)
	if e.Ready() {
		t.Error("a standby that knows no leader must not be ready")
	}
	if code, _ := do(t, h, "GET", "/api/v1/status"); code != http.StatusServiceUnavailable {
		t.Errorf("no leader: %d", code)
	}

	e.leader.Store(strings.TrimPrefix(leader.URL, "http://"))
	if !e.Ready() {
		t.Error("a standby that knows the leader is ready")
	}
	if code, body := do(t, h, "GET", "/api/v1/objects?q=a"); code != 200 || body != "leader:/api/v1/objects?q=a" {
		t.Errorf("forwarded: %d %q", code, body)
	}
	if code, _ := do(t, h, "POST", "/api/v1/objects"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST on a standby: %d", code)
	}
	// A request another replica already forwarded is never forwarded again.
	if code, _ := do(t, h, "GET", "/", forwardedHeader, "1"); code != http.StatusServiceUnavailable {
		t.Errorf("forwarded twice: %d", code)
	}

	e.leading.Store(true)
	if code, body := do(t, h, "GET", "/"); code != 200 || body != "local" {
		t.Errorf("leader serves itself: %d %q", code, body)
	}
}
