package project

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const v2XR = `{
  "apiVersion": "platform.stub.planespotter.dev/v1beta1", "kind": "XApp",
  "metadata": {"name": "xapp-1", "namespace": "team-01", "uid": "u-1", "resourceVersion": "42", "generation": 3,
    "creationTimestamp": "2026-12-07T10:00:00Z", "labels": {"env": "prod"},
    "annotations": {"crossplane.io/paused": "true"},
    "managedFields": [{"manager": "x", "fieldsV1": {"f:spec": {}}}]},
  "spec": {"parameters": {"size": "large"}, "crossplane": {
    "compositionRef": {"name": "xapp-default"}, "compositionRevisionRef": {"name": "xapp-default-abc"},
    "resourceRefs": [{"apiVersion": "storage.aws.m.stub.planespotter.dev/v1beta1", "kind": "Bucket", "name": "b-1"},
                     {"apiVersion": "v1", "kind": "ConfigMap", "name": "cm-1", "namespace": "team-01"}]}},
  "status": {"conditions": [
    {"type": "Synced", "status": "True", "reason": "ReconcileSuccess", "lastTransitionTime": "2026-12-07T10:00:05Z"},
    {"type": "Ready", "status": "False", "reason": "Creating", "message": "Unready resources: b-1", "lastTransitionTime": "2026-12-07T10:00:06Z"}]}
}`

const v1XR = `{
  "apiVersion": "legacy.stub.planespotter.dev/v1beta1", "kind": "XLegacyApp",
  "metadata": {"name": "xlegacyapp-1", "uid": "u-2", "resourceVersion": "43", "creationTimestamp": "2026-12-07T10:00:00Z"},
  "spec": {"compositionRef": {"name": "legacy"}, "claimRef": {"apiVersion": "legacy.stub.planespotter.dev/v1beta1", "kind": "LegacyApp", "namespace": "team-02", "name": "app"},
    "resourceRefs": [{"apiVersion": "storage.aws.stub.planespotter.dev/v1beta1", "kind": "Bucket", "name": "b-2"}]},
  "status": {"conditions": [{"type": "Ready", "status": "True", "reason": "Available", "lastTransitionTime": "2026-12-07T10:00:06Z"}]}
}`

const mr = `{
  "apiVersion": "storage.aws.m.stub.planespotter.dev/v1beta1", "kind": "Bucket",
  "metadata": {"name": "b-1", "namespace": "team-01", "uid": "u-3", "resourceVersion": "44", "generation": 1,
    "creationTimestamp": "2026-12-07T10:00:01Z", "deletionTimestamp": "2026-12-07T11:00:00Z",
    "finalizers": ["finalizer.managedresource.crossplane.io"],
    "annotations": {"crossplane.io/external-name": "b-1-ext"},
    "labels": {"crossplane.io/composite": "xapp-1"},
    "ownerReferences": [{"apiVersion": "platform.stub.planespotter.dev/v1beta1", "kind": "XApp", "name": "xapp-1", "uid": "u-1", "controller": true}]},
  "spec": {"forProvider": {"region": "eu-west-1", "tags": {"a": "b"}}, "providerConfigRef": {"name": "default"}},
  "status": {"observedGeneration": 1, "atProvider": {"arn": "arn:aws:s3:::b-1"}, "conditions": [
    {"type": "Synced", "status": "False", "reason": "ReconcileError", "message": "boom", "lastTransitionTime": "2026-12-07T10:00:05Z"}]}
}`

func sortLabels(o *Obj) {
	sort.Slice(o.Labels, func(i, j int) bool { return o.Labels[i].K < o.Labels[j].K })
}

// The typed decode and the generic decode must produce the same projection,
// or the two ingestion paths the benchmark compares are not comparable.
func TestSlimAndUnstructuredAgree(t *testing.T) {
	for name, doc := range map[string]string{"v2 composite": v2XR, "v1 composite": v1XR, "managed resource": mr} {
		t.Run(name, func(t *testing.T) {
			var s Slim
			if err := json.Unmarshal([]byte(doc), &s); err != nil {
				t.Fatal(err)
			}
			// The Kubernetes decoder, as client-go uses it: integers stay integers.
			u := &unstructured.Unstructured{}
			if err := u.UnmarshalJSON([]byte(doc)); err != nil {
				t.Fatal(err)
			}
			a, b := FromSlim(&s, NewInterner()), FromUnstructured(u, NewInterner())
			sortLabels(&a)
			sortLabels(&b)
			if !reflect.DeepEqual(a, b) {
				t.Errorf("projections differ:\n slim:         %+v\n unstructured: %+v", a, b)
			}
		})
	}
}

func TestRefShapes(t *testing.T) {
	project := func(doc string) Obj {
		var s Slim
		if err := json.Unmarshal([]byte(doc), &s); err != nil {
			t.Fatal(err)
		}
		return FromSlim(&s, NewInterner())
	}
	v2 := project(v2XR)
	if len(v2.Refs) != 2 || v2.Refs[0].Kind != "Bucket" || v2.Refs[1].Namespace != "team-01" {
		t.Errorf("v2 refs: %+v", v2.Refs)
	}
	if v2.Composition != "xapp-default" || v2.Revision != "xapp-default-abc" || !v2.Paused {
		t.Errorf("v2 composition %q revision %q paused %v", v2.Composition, v2.Revision, v2.Paused)
	}
	if v2.Ready.Status != 0 || v2.Synced.Status != 1 {
		t.Errorf("v2 conditions: ready %d synced %d", v2.Ready.Status, v2.Synced.Status)
	}
	v1 := project(v1XR)
	if len(v1.Refs) != 1 || v1.Refs[0].Name != "b-2" || v1.Composition != "legacy" {
		t.Errorf("v1 refs %+v composition %q", v1.Refs, v1.Composition)
	}
	if v1.Synced.Status != -1 {
		t.Errorf("absent condition should be unknown, got %d", v1.Synced.Status)
	}
	m := project(mr)
	if m.Owner != "u-1" || m.ExternalName != "b-1-ext" || m.ProviderConfig != "default" || !m.Deleting || m.Finalizers != 1 {
		t.Errorf("managed resource: %+v", m)
	}
}
