package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/kubeforge-io/planespotter/internal/index"
	"github.com/kubeforge-io/planespotter/internal/kube"
	"github.com/kubeforge-io/planespotter/internal/semantics"
)

// Getter reads from the API server. It is the read-only client: GET only,
// and never a Secret.
type Getter interface {
	Get(ctx context.Context, path string, q url.Values) (*http.Response, error)
}

// objectPath is where the API server serves the object.
func objectPath(k index.Kind, o *semantics.Obj) string {
	p := "/apis/" + k.Group + "/" + k.Version
	if k.Group == "" {
		p = "/api/" + k.Version
	}
	if o.Namespace != "" {
		p += "/namespaces/" + url.PathEscape(o.Namespace)
	}
	return p + "/" + k.Resource + "/" + url.PathEscape(o.Name)
}

// hidden are the fields left out of the YAML view. managedFields is noise,
// as kubectl agrees. The last-applied annotation repeats the whole spec, and
// is where a value someone once applied in clear text would linger.
var hiddenAnnotations = []string{"kubectl.kubernetes.io/last-applied-configuration"}

// full fetches the object as the API server holds it now. Nothing is
// cached. It answers the request itself when the object cannot be had.
func full(ix *index.Index, c Getter, w http.ResponseWriter, r *http.Request) (obj, meta map[string]any, k index.Kind, o *semantics.Obj, ok bool) {
	o, found := ix.Get(r.PathValue("uid"))
	if !found {
		writeError(w, http.StatusNotFound, "no such object; it may have been deleted")
		return
	}
	k, found = ix.KindByID(o.KindID)
	if !found || c == nil {
		writeError(w, http.StatusServiceUnavailable, "the API server cannot be asked for this object")
		return
	}
	resp, err := c.Get(r.Context(), objectPath(k, o), nil)
	if err != nil {
		upstreamError(w, err)
		return
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	dec.UseNumber() // keep numbers exactly as the API server wrote them
	if err := dec.Decode(&obj); err != nil {
		writeError(w, http.StatusBadGateway, "the API server's answer could not be read")
		return
	}
	meta, _ = obj["metadata"].(map[string]any)
	if uid, _ := meta["uid"].(string); uid != o.UID {
		writeError(w, http.StatusNotFound, "this object was deleted and another now has its name")
		return
	}
	return obj, meta, k, o, true
}

// rawYAML returns the object as YAML: what is shown is what the API server
// holds at this moment.
func rawYAML(ix *index.Index, c Getter, w http.ResponseWriter, r *http.Request) {
	obj, meta, k, o, ok := full(ix, c, w, r)
	if !ok {
		return
	}
	var hidden []string
	if _, ok := meta["managedFields"]; ok {
		delete(meta, "managedFields")
		hidden = append(hidden, "metadata.managedFields")
	}
	if ann, _ := meta["annotations"].(map[string]any); ann != nil {
		for _, a := range hiddenAnnotations {
			if _, ok := ann[a]; ok {
				delete(ann, a)
				hidden = append(hidden, "metadata.annotations["+a+"]")
			}
		}
		if len(ann) == 0 {
			delete(meta, "annotations")
		}
	}
	// Keys in the order people read manifests in, then the rest.
	var out bytes.Buffer
	for _, key := range orderedKeys(obj) {
		part, err := yaml.Marshal(map[string]any{key: obj[key]})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "the object could not be written as YAML")
			return
		}
		out.Write(part)
	}
	resource := k.Resource
	if k.Group != "" {
		resource += "." + k.Group
	}
	cmd := "kubectl get " + resource + " " + o.Name
	if o.Namespace != "" {
		cmd += " -n " + o.Namespace
	}
	rv, _ := meta["resourceVersion"].(string)
	writeJSON(w, http.StatusOK, map[string]any{
		"yaml": out.String(), "resourceVersion": rv, "hidden": hidden, "command": cmd + " -o yaml",
	})
}

// step is one step of a function pipeline, as a composition, a composition
// revision or an operation defines it.
type step struct {
	Name     string `json:"name"`
	Function string `json:"function"`
	// Object is the function, when it is installed.
	Object *row `json:"object,omitempty"`
	// Input is what the step hands its function, as YAML.
	Input string `json:"input,omitempty"`
	// Credentials names what the step passes on. Secrets are named in the
	// object, never read.
	Credentials []string `json:"credentials,omitempty"`
}

// pipeline returns the steps a composition or an operation runs, in order,
// each with the function it calls and what it hands it. The steps are read
// from the object as it is now: their inputs are not kept in memory.
func pipeline(ix *index.Index, c Getter, w http.ResponseWriter, r *http.Request) {
	obj, _, _, _, ok := full(ix, c, w, r)
	if !ok {
		return
	}
	spec, _ := obj["spec"].(map[string]any)
	// Scheduled and watching operations keep theirs in a template.
	if t, _ := spec["operationTemplate"].(map[string]any); t != nil {
		spec, _ = t["spec"].(map[string]any)
	}
	mode, _ := spec["mode"].(string)
	raw, _ := spec["pipeline"].([]any)
	rel := &relator{ix: ix}
	fns := map[string]*semantics.Obj{}
	for _, f := range rel.core("Function") {
		fns[f.Name] = f
	}
	steps := []step{}
	for _, e := range raw {
		m, _ := e.(map[string]any)
		st := step{}
		st.Name, _ = m["step"].(string)
		if ref, _ := m["functionRef"].(map[string]any); ref != nil {
			st.Function, _ = ref["name"].(string)
		}
		if f := fns[st.Function]; f != nil {
			fr := toRow(f)
			st.Object = &fr
		}
		if in, ok := m["input"]; ok && in != nil {
			if y, err := yaml.Marshal(in); err == nil {
				st.Input = string(y)
			}
		}
		creds, _ := m["credentials"].([]any)
		for _, cr := range creds {
			if cm, _ := cr.(map[string]any); cm != nil {
				if n, _ := cm["name"].(string); n != "" {
					st.Credentials = append(st.Credentials, n)
				}
			}
		}
		steps = append(steps, st)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": mode, "steps": steps})
}

func orderedKeys(obj map[string]any) []string {
	first := []string{"apiVersion", "kind", "metadata", "spec", "status"}
	var keys, rest []string
	for _, k := range first {
		if _, ok := obj[k]; ok {
			keys = append(keys, k)
		}
	}
	for k := range obj {
		if !strings.Contains(" apiVersion kind metadata spec status ", " "+k+" ") {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

func upstreamError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kube.ErrSecret):
		writeError(w, http.StatusForbidden, "Planespotter never reads Secrets")
	case kube.IsStatus(err, http.StatusNotFound):
		writeError(w, http.StatusNotFound, "the API server no longer has this object")
	case kube.IsStatus(err, http.StatusForbidden):
		writeError(w, http.StatusForbidden, "Planespotter is not allowed to read this")
	default:
		writeError(w, http.StatusBadGateway, "the API server did not answer: "+err.Error())
	}
}

type event struct {
	Type    string `json:"type"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Count   int    `json:"count"`
	First   int64  `json:"first,omitempty"`
	Last    int64  `json:"last"`
	Source  string `json:"source,omitempty"`
}

// events returns what the API server still remembers happening to the
// object: what `kubectl describe` shows at its end. Kubernetes keeps events
// for about an hour.
func events(ix *index.Index, c Getter, w http.ResponseWriter, r *http.Request) {
	o, ok := ix.Get(r.PathValue("uid"))
	if !ok {
		writeError(w, http.StatusNotFound, "no such object; it may have been deleted")
		return
	}
	if c == nil {
		writeError(w, http.StatusServiceUnavailable, "the API server cannot be asked for events")
		return
	}
	// Events live in the namespace of what they are about, and those about
	// a cluster-scoped object in "default". Asking there, not across the
	// cluster, keeps one click from being a scan of every event there is.
	ns := o.Namespace
	if ns == "" {
		ns = "default"
	}
	resp, err := c.Get(r.Context(), "/api/v1/namespaces/"+url.PathEscape(ns)+"/events",
		url.Values{"fieldSelector": {"involvedObject.uid=" + o.UID}, "limit": {"200"}})
	if kube.IsStatus(err, http.StatusForbidden) {
		writeJSON(w, http.StatusOK, map[string]any{"events": []event{}, "unavailable": "Planespotter is not allowed to read events in this cluster"})
		return
	}
	if err != nil {
		upstreamError(w, err)
		return
	}
	defer resp.Body.Close()
	var list struct {
		Items []struct {
			Type, Reason, Message         string
			Count                         int
			FirstTimestamp, LastTimestamp string
			EventTime                     string
			ReportingComponent            string
			Source                        struct{ Component string }
			Series                        *struct {
				Count            int
				LastObservedTime string
			}
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		writeError(w, http.StatusBadGateway, "the API server's answer could not be read")
		return
	}
	out := make([]event, 0, len(list.Items))
	for _, e := range list.Items {
		ev := event{Type: e.Type, Reason: e.Reason, Message: e.Message, Count: max(e.Count, 1),
			First: semantics.Unix(e.FirstTimestamp), Last: semantics.Unix(e.LastTimestamp), Source: e.Source.Component}
		if ev.Source == "" {
			ev.Source = e.ReportingComponent
		}
		if e.Series != nil {
			ev.Count, ev.Last = max(e.Series.Count, ev.Count), max(ev.Last, semantics.Unix(e.Series.LastObservedTime))
		}
		if ev.Last == 0 {
			ev.Last = semantics.Unix(e.EventTime)
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last > out[j].Last })
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}
