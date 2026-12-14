// Command fakeapi stands in for a Kubernetes API server in the browser
// tests. It serves one small, fixed Crossplane installation (fixture.go)
// with the handful of requests Planespotter makes: list and watch a
// collection, get one object, and list events.
//
// It exists so the tests are fast and say the same thing every run: no
// cluster, no containers, and every case the UI has to show is in the
// fixture on purpose, including the awkward ones (a kind that may not be
// read, a provider config that does not exist, a function that is not
// installed). How Planespotter talks to a real API server is tested
// elsewhere: internal/ingest has its own tests, and CI installs the chart
// into a kind cluster.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
)

type obj = map[string]any

type server struct {
	mu sync.Mutex
	// lists holds every collection by its path; forbidden marks those the
	// "cluster" refuses to serve.
	lists     map[string][]obj
	forbidden map[string]bool
	events    []obj
	watchers  map[string][]chan obj
	rv        int
	// asked counts requests per collection, so a test can tell what was
	// never asked for.
	asked map[string]int
	// kubernetes is the version the "API server" says it is.
	kubernetes string
}

// crossplane installs Crossplane itself, the way its chart does: the
// Deployment whose image says which version runs.
func (s *server) crossplane(version string) {
	s.lists["/apis/apps/v1/deployments"] = []obj{{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": obj{"name": "crossplane", "namespace": "crossplane-system", "uid": "uid-crossplane-deployment", "resourceVersion": "1",
			"labels": obj{"app": "crossplane", "app.kubernetes.io/version": strings.TrimPrefix(version, "v")}},
		"spec": obj{"template": obj{"spec": obj{"containers": []obj{{"name": "crossplane", "image": "xpkg.crossplane.io/crossplane/crossplane:" + version}}}}},
	}}
}

func main() {
	port := flag.Int("port", 18443, "port to serve on, on 127.0.0.1")
	kubeconfig := flag.String("kubeconfig-out", "", "write a kubeconfig that points here")
	which := flag.String("cluster", "e2e", "the cluster to pretend to be: e2e, the small one the tests assert on, or demo, the larger one the README's pictures are taken of")
	flag.Parse()
	s := &server{lists: map[string][]obj{}, forbidden: map[string]bool{}, watchers: map[string][]chan obj{}, asked: map[string]int{}, rv: 1000}
	context := "e2e-cluster"
	switch *which {
	case "e2e":
		s.kubernetes = "v1.35.1"
		s.crossplane("v2.2.0")
		fixture(s)
	case "demo":
		s.kubernetes = "v1.35.2"
		s.crossplane("v2.2.1")
		demo(s)
		context = "prod-euw1"
	default:
		log.Fatalf("no cluster called %q", *which)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	if *kubeconfig != "" {
		cfg := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: %[2]s
clusters: [{name: e2e, cluster: {server: "http://%[1]s"}}]
users: [{name: e2e, user: {}}]
contexts: [{name: %[2]s, context: {cluster: e2e, user: e2e}}]
`, addr, context)
		if err := os.WriteFile(*kubeconfig, []byte(cfg), 0o600); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("fake API server on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, s))
}

func status(w http.ResponseWriter, code int, reason, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(obj{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "message": msg, "code": code})
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	q := r.URL.Query()
	switch {
	case path == "/readyz":
		w.Write([]byte("ok"))
		return
	case path == "/version":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(obj{"major": "1", "minor": "35", "gitVersion": s.kubernetes})
		return
	case strings.HasPrefix(path, "/__e2e/"):
		s.control(w, r, strings.TrimPrefix(path, "/__e2e/"))
		return
	case r.Method != http.MethodGet:
		// Planespotter only reads. Anything else reaching the "cluster"
		// is a bug the tests should see.
		log.Printf("REFUSED %s %s", r.Method, r.URL.Path)
		s.mu.Lock()
		s.asked["writes"]++
		s.mu.Unlock()
		status(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "the fake API server is read-only")
		return
	case strings.HasPrefix(path, "/api/v1/namespaces/") && strings.HasSuffix(path, "/events"):
		s.listEvents(w, strings.Split(path, "/")[4], q.Get("fieldSelector"))
		return
	}

	s.mu.Lock()
	items, isList := s.lists[path]
	denied := s.forbidden[path]
	if isList || denied {
		s.asked[path]++
	}
	s.mu.Unlock()
	switch {
	case denied:
		status(w, http.StatusForbidden, "Forbidden", fmt.Sprintf("%s is forbidden: User \"system:serviceaccount:planespotter:planespotter\" cannot list resource in API group at the cluster scope", path))
	case isList && q.Get("watch") == "true":
		s.watch(w, r, path)
	case isList:
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(obj{"kind": "List", "apiVersion": "v1", "metadata": obj{"resourceVersion": fmt.Sprint(s.rv)}, "items": items})
	default:
		if o := s.find(path); o != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(o)
			return
		}
		status(w, http.StatusNotFound, "NotFound", "the server could not find the requested resource")
	}
}

// find returns one object by its own path: its collection's path, with
// namespaces/<ns> before the plural for a namespaced object, and its name.
func (s *server) find(path string) obj {
	s.mu.Lock()
	defer s.mu.Unlock()
	for coll, items := range s.lists {
		i := strings.LastIndex(coll, "/")
		for _, o := range items {
			m := o["metadata"].(obj)
			p := coll + "/" + m["name"].(string)
			if ns, _ := m["namespace"].(string); ns != "" {
				p = coll[:i] + "/namespaces/" + ns + coll[i:] + "/" + m["name"].(string)
			}
			if p == path {
				return o
			}
		}
	}
	return nil
}

// watch holds the request open and sends what control changes. It refuses
// a streaming list, so Planespotter lists and then watches, which is the
// path every API server supports.
func (s *server) watch(w http.ResponseWriter, r *http.Request, path string) {
	if r.URL.Query().Get("sendInitialEvents") == "true" {
		status(w, http.StatusBadRequest, "BadRequest", "sendInitialEvents is not supported")
		return
	}
	ch := make(chan obj, 16)
	s.mu.Lock()
	s.watchers[path] = append(s.watchers[path], ch)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.(http.Flusher).Flush()
	enc := json.NewEncoder(w)
	for {
		select {
		case ev := <-ch:
			enc.Encode(ev)
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func (s *server) listEvents(w http.ResponseWriter, ns, selector string) {
	uid := strings.TrimPrefix(selector, "involvedObject.uid=")
	out := []obj{}
	s.mu.Lock()
	for _, e := range s.events {
		in := e["involvedObject"].(obj)
		if in["uid"] == uid && e["metadata"].(obj)["namespace"] == ns {
			out = append(out, e)
		}
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(obj{"kind": "EventList", "apiVersion": "v1", "metadata": obj{}, "items": out})
}

// control is how a test changes the "cluster" or asks what was requested
// of it. It is not part of any API Planespotter knows.
func (s *server) control(w http.ResponseWriter, r *http.Request, what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch what {
	case "asked":
		json.NewEncoder(w).Encode(s.asked)
	case "set-ready":
		// Make one object ready or not, the way its controller would.
		uid, ready := r.URL.Query().Get("uid"), r.URL.Query().Get("ready")
		for path, items := range s.lists {
			for _, o := range items {
				m := o["metadata"].(obj)
				if m["uid"] != uid {
					continue
				}
				s.rv++
				m["resourceVersion"] = fmt.Sprint(s.rv)
				st := obj{"conditions": []obj{cond("Synced", "True", "ReconcileSuccess", "", 1), cond("Ready", ready, map[string]string{"True": "Available", "False": "Unavailable"}[ready], "", 0)}}
				o["status"] = st
				for _, ch := range s.watchers[path] {
					ch <- obj{"type": "MODIFIED", "object": o}
				}
				w.Write([]byte("ok"))
				return
			}
		}
		http.Error(w, "no object with that uid", http.StatusNotFound)
	default:
		http.Error(w, "unknown control", http.StatusNotFound)
	}
}
