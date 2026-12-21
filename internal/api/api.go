// Package api serves the HTTP API and the UI. Every route is a read.
package api

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

const (
	defaultLimit = 100
	maxLimit     = 500
)

// Info is fixed for the life of the process.
type Info struct {
	Version string `json:"version"`
	Cluster string `json:"cluster"` // kubeconfig context, or --cluster-name in a cluster
}

// New returns the handler for everything Planespotter serves.
// c reads full objects and events on request; it may be nil, and then those
// views say they are unavailable.
func New(ix *index.Index, c Getter, ui fs.FS, info Info) http.Handler {
	mux := http.NewServeMux()
	vs := &versions{c: c}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("/api/v1/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			Info
			index.Status
		}{info, ix.Status()})
	})
	mux.HandleFunc("/api/v1/kinds", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"kinds": ix.Kinds()})
	})
	mux.HandleFunc("/api/v1/objects", func(w http.ResponseWriter, r *http.Request) { objects(ix, w, r) })
	mux.HandleFunc("/api/v1/suggest", func(w http.ResponseWriter, r *http.Request) { suggest(ix, w, r) })
	mux.HandleFunc("/api/v1/objects/{uid}", func(w http.ResponseWriter, r *http.Request) { object(ix, w, r) })
	mux.HandleFunc("/api/v1/objects/{uid}/tree", func(w http.ResponseWriter, r *http.Request) { tree(ix, w, r) })
	mux.HandleFunc("/api/v1/objects/{uid}/yaml", func(w http.ResponseWriter, r *http.Request) { rawYAML(ix, c, w, r) })
	mux.HandleFunc("/api/v1/objects/{uid}/pipeline", func(w http.ResponseWriter, r *http.Request) { pipeline(ix, c, w, r) })
	mux.HandleFunc("/api/v1/objects/{uid}/events", func(w http.ResponseWriter, r *http.Request) { events(ix, c, w, r) })
	mux.HandleFunc("/api/v1/overview", func(w http.ResponseWriter, r *http.Request) { overview(ix, w, r) })
	mux.HandleFunc("/api/v1/versions", vs.serve)
	mux.HandleFunc("/api/v1/packages", func(w http.ResponseWriter, r *http.Request) { packages(ix, w, r) })
	mux.HandleFunc("/api/v1/apis", func(w http.ResponseWriter, r *http.Request) { apis(ix, w, r) })
	mux.HandleFunc("/api/v1/errors", func(w http.ResponseWriter, r *http.Request) { errorClusters(ix, w, r) })
	mux.HandleFunc("/api/v1/stream", func(w http.ResponseWriter, r *http.Request) { stream(ix, w, r) })
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	mux.Handle("/", spa(ui))
	return readOnly(headers(mux))
}

// LocalOnly refuses a request that was not addressed to this machine by
// name. A local instance listens on 127.0.0.1 only, but a web page open in
// the same browser can still reach it by pointing a name of its own at
// 127.0.0.1; such a request carries that name as its Host, and is refused.
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		switch strings.Trim(host, "[]") {
		case "127.0.0.1", "localhost", "::1":
			next.ServeHTTP(w, r)
		default:
			writeError(w, http.StatusForbidden, "this instance answers on localhost only")
		}
	})
}

// readOnly rejects every method that could change something, before any
// routing: there is no handler a write could reach.
func readOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "Planespotter is read-only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

type row struct {
	UID        string `json:"uid"`
	Role       string `json:"role"`
	Category   string `json:"category"`
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	State      string `json:"state"`
	Ready      string `json:"ready"`
	Synced     string `json:"synced"`
	Summary    string `json:"summary,omitempty"`
	Created    int64  `json:"created"`
	// Since is when the condition that decides its health last changed.
	Since  int64 `json:"since,omitempty"`
	Paused bool  `json:"paused,omitempty"`
	// Error names the failure this resource shares with others, if any.
	Error string `json:"error,omitempty"`
}

func tri(c *semantics.Cond) string {
	switch {
	case c == nil:
		return ""
	case c.Status > 0:
		return "True"
	case c.Status == 0:
		return "False"
	}
	return "Unknown"
}

func objects(ix *index.Index, w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	q, err := query.Parse(p.Get("q"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := defaultLimit
	if s := p.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = min(n, maxLimit)
	}
	var after *index.Cursor
	if s := p.Get("cursor"); s != "" {
		raw, err := base64.RawURLEncoding.DecodeString(s)
		after = &index.Cursor{}
		if err != nil || json.Unmarshal(raw, after) != nil {
			writeError(w, http.StatusBadRequest, "cursor is not valid")
			return
		}
	}
	var order index.Order
	if s := p.Get("sort"); s != "" {
		order = index.Order{By: strings.TrimPrefix(s, "-"), Desc: strings.HasPrefix(s, "-")}
		if !slices.Contains(index.Columns, order.By) {
			writeError(w, http.StatusBadRequest, "sort is one of "+strings.Join(index.Columns, ", ")+", with a - before it to turn the order round")
			return
		}
	}
	res := ix.QueryOrdered(q, order, after, limit)
	out := struct {
		Query  string                    `json:"query"`
		Total  int                       `json:"total"`
		Rows   []row                     `json:"rows"`
		Facets map[string]map[string]int `json:"facets"`
		// Unready counts, per facet value, those that are not ready.
		Unready map[string]map[string]int `json:"unready"`
		Next    string                    `json:"nextCursor,omitempty"`
	}{Query: q.String(), Total: res.Total, Rows: make([]row, 0, len(res.Rows)), Facets: res.Facets, Unready: res.Unready}
	for _, o := range res.Rows {
		out.Rows = append(out.Rows, toRow(o))
	}
	if res.Next != nil {
		raw, _ := json.Marshal(res.Next)
		out.Next = base64.RawURLEncoding.EncodeToString(raw)
	}
	writeJSON(w, http.StatusOK, out)
}

// suggest answers what a filter offers while it is typed: without a key,
// the keys there are; with one, its values among what the rest of the
// filter, q, selects.
func suggest(ix *index.Index, w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	if !p.Has("key") {
		writeJSON(w, http.StatusOK, map[string]any{"keys": query.Docs})
		return
	}
	key, ok := query.Canonical(p.Get("key"))
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown filter "+strconv.Quote(p.Get("key")))
		return
	}
	// The rest of the filter narrows the values; if it does not parse yet,
	// because it is still being typed, the values are those of everything.
	q, err := query.Parse(p.Get("q"))
	if err != nil {
		q = query.Query{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"values": ix.Values(q, key, p.Get("v"), 12)})
}

// pages are the paths the UI itself routes. Anything else that is not a file
// does not exist, and is answered so: a scraper asking for /metrics gets a
// 404 it understands, not a page of HTML with a 200.
func isPage(path string) bool {
	switch path {
	case "/", "/resources", "/apis", "/packages", "/errors":
		return true
	}
	return strings.HasPrefix(path, "/o/")
}

// spa serves the built UI, and index.html for the UI's own paths so deep
// links load the application.
func spa(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(ui, name); err != nil {
			if !isPage(r.URL.Path) {
				http.NotFound(w, r)
				return
			}
			page, err := fs.ReadFile(ui, "index.html")
			if err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.Write([]byte("The UI is not built into this binary. Run `make ui build`. The API is at /api/v1/.\n"))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(page)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
