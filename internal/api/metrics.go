package api

import (
	"bytes"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/query"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// Metrics are counts, never one series per resource: what Prometheus has to
// hold grows with the kinds and namespaces of a cluster, not with its
// resources. Kind and namespace are two families for the same reason: as
// labels of one they would multiply.
//
// The label values are the ones the filter takes (state:unhealthy,
// synced:false), so an alert and the list it leads to are spelled alike.

// perKind is the labels of planespotter_resources.
type perKind struct{ category, group, kind, provider, state, synced, ready string }

// perNamespace is the labels of planespotter_namespace_resources.
type perNamespace struct{ namespace, category, state, synced, ready string }

// metrics renders the page once per revision of the index: a scrape of a
// cluster nothing changed in costs nothing.
type metrics struct {
	ix   *index.Index
	info Info

	mu   sync.Mutex
	rev  uint64
	body []byte // the resource families, as of rev
}

func (m *metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	var b bytes.Buffer
	family(&b, "planespotter_build_info", "The version that is running, and the cluster name it was given.")
	sample(&b, "planespotter_build_info", 1, "version", m.info.Version, "cluster", m.info.Cluster)

	st := m.ix.Status()
	family(&b, "planespotter_index_ready", "1 once every kind that may be read has been listed; 0 before, and on a replica that is not the one watching the cluster.")
	sample(&b, "planespotter_index_ready", btoi(st.State == "ready"))
	family(&b, "planespotter_objects", "Everything read from the cluster, Crossplane's own objects included.")
	sample(&b, "planespotter_objects", st.Objects)
	family(&b, "planespotter_kinds", "Kinds followed, by how reading them goes: pending, syncing, synced, forbidden (RBAC refuses) or failed.")
	for _, s := range sortedKeys(st.Kinds) {
		sample(&b, "planespotter_kinds", st.Kinds[s], "state", s)
	}
	b.Write(m.resources())

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b.Bytes())
}

func (m *metrics) resources() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	// The revision is read before the objects: a change in between is
	// counted now and makes the next scrape count again.
	rev := m.ix.Revision()
	if m.body != nil && rev == m.rev {
		return m.body
	}
	kinds, namespaces := map[perKind]int{}, map[perNamespace]int{}
	m.ix.Each(func(o *semantics.Obj) {
		v := func(key string) string { s, _ := query.Indexed(o, key); return s }
		category, state, synced, ready := v("category"), v("state"), v("synced"), v("ready")
		kinds[perKind{category, v("group"), o.Kind, o.Provider, state, synced, ready}]++
		namespaces[perNamespace{o.Namespace, category, state, synced, ready}]++
	})

	var b bytes.Buffer
	family(&b, "planespotter_resources", "Resources by kind, with their state and their Synced and Ready conditions. A kind with nothing in a state has no series for it.")
	lines := make([]string, 0, len(kinds))
	for k, n := range kinds {
		lines = append(lines, line("planespotter_resources", n, "category", k.category, "group", k.group, "kind", k.kind,
			"provider", k.provider, "state", k.state, "synced", k.synced, "ready", k.ready))
	}
	writeSorted(&b, lines)
	family(&b, "planespotter_namespace_resources", "The same resources by namespace. What has no namespace is under the empty one.")
	lines = lines[:0]
	for k, n := range namespaces {
		lines = append(lines, line("planespotter_namespace_resources", n, "namespace", k.namespace, "category", k.category,
			"state", k.state, "synced", k.synced, "ready", k.ready))
	}
	writeSorted(&b, lines)
	m.rev, m.body = rev, b.Bytes()
	return m.body
}

func family(b *bytes.Buffer, name, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
}

func sample(b *bytes.Buffer, name string, n int, labels ...string) {
	b.WriteString(line(name, n, labels...))
}

// escape is what the text format asks of a label value.
var escape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// line is one sample. Labels are name and value in turn; one without a
// value is left out, which Prometheus reads the same as an empty one.
func line(name string, n int, labels ...string) string {
	var b strings.Builder
	b.WriteString(name)
	sep := byte('{')
	for i := 0; i+1 < len(labels); i += 2 {
		if labels[i+1] == "" {
			continue
		}
		b.WriteByte(sep)
		sep = ','
		b.WriteString(labels[i])
		b.WriteString(`="`)
		escape.WriteString(&b, labels[i+1])
		b.WriteByte('"')
	}
	if sep == ',' {
		b.WriteByte('}')
	}
	fmt.Fprintf(&b, " %d\n", n)
	return b.String()
}

func writeSorted(b *bytes.Buffer, lines []string) {
	sort.Strings(lines)
	for _, l := range lines {
		b.WriteString(l)
	}
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
