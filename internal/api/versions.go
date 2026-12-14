package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kubeforge-io/planespotter/internal/kube"
)

// version is what one part of the control plane runs. Why says, when the
// version is not known, what stood in the way.
type version struct {
	Version string `json:"version,omitempty"`
	Why     string `json:"why,omitempty"`
}

type versionsOut struct {
	Kubernetes version `json:"kubernetes"`
	Crossplane version `json:"crossplane"`
}

// crossplaneDeployment is what Crossplane's chart calls its Deployment, in
// whatever namespace it is installed.
const crossplaneDeployment = "crossplane"

// versionsFor is how long an answer is kept. Versions change with an
// upgrade, so nothing is gained by asking more often.
const versionsFor = time.Minute

// versions answers which Kubernetes and which Crossplane the cluster runs.
// Neither is in the index: the API server says its own version, and
// Crossplane's is the image of its Deployment. Both are asked for when the
// overview is, at most once a minute.
type versions struct {
	c   Getter
	mu  sync.Mutex
	at  time.Time
	out versionsOut
}

func (v *versions) serve(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.at.IsZero() || time.Since(v.at) > versionsFor {
		// Not the request's context: the answer is kept for whoever asks next.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		v.out = versionsOut{kubernetesVersion(ctx, v.c), crossplaneVersion(ctx, v.c)}
		cancel()
		v.at = time.Now()
	}
	writeJSON(w, http.StatusOK, v.out)
}

func getInto(ctx context.Context, c Getter, path string, q url.Values, into any) error {
	resp, err := c.Get(ctx, path, q)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(into)
}

func kubernetesVersion(ctx context.Context, c Getter) version {
	if c == nil {
		return version{Why: "The API server cannot be asked"}
	}
	var out struct {
		GitVersion string `json:"gitVersion"`
	}
	switch err := getInto(ctx, c, "/version", nil, &out); {
	case kube.IsStatus(err, http.StatusForbidden, http.StatusUnauthorized):
		return version{Why: "Planespotter may not read the API server's /version"}
	case err != nil || out.GitVersion == "":
		return version{Why: "The API server did not say its version"}
	}
	return version{Version: out.GitVersion}
}

// crossplaneVersion reads the Deployment called crossplane, wherever it is:
// a list of every namespace narrowed to that one name, which is all the
// chart's ClusterRole grants on Deployments.
func crossplaneVersion(ctx context.Context, c Getter) version {
	if c == nil {
		return version{Why: "The API server cannot be asked"}
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Name  string `json:"name"`
							Image string `json:"image"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		} `json:"items"`
	}
	q := url.Values{"fieldSelector": {"metadata.name=" + crossplaneDeployment}}
	switch err := getInto(ctx, c, "/apis/apps/v1/deployments", q, &list); {
	case kube.IsStatus(err, http.StatusForbidden, http.StatusUnauthorized):
		return version{Why: "Planespotter may not read the Deployment called crossplane; the chart's rbac.crossplaneDeployment grants it"}
	case err != nil:
		return version{Why: "The API server could not be asked for the Deployment called crossplane"}
	}
	for _, d := range list.Items {
		if d.Metadata.Name != crossplaneDeployment {
			continue
		}
		// What runs is the image; the label is what the chart was at, and
		// stands in when the image is pinned by digest alone.
		cs := d.Spec.Template.Spec.Containers
		for i := range cs {
			if cs[i].Name == crossplaneDeployment || len(cs) == 1 {
				if t := imageTag(cs[i].Image); t != "" {
					return version{Version: t}
				}
			}
		}
		if l := d.Metadata.Labels["app.kubernetes.io/version"]; l != "" {
			return version{Version: "v" + strings.TrimPrefix(l, "v")}
		}
	}
	return version{Why: "No Deployment called crossplane was found, or it does not say its version"}
}

// imageTag is the tag of an image reference, or "" when it has none.
func imageTag(image string) string {
	image, _, _ = strings.Cut(image, "@")
	name := image[strings.LastIndex(image, "/")+1:]
	_, tag, _ := strings.Cut(name, ":")
	return tag
}
