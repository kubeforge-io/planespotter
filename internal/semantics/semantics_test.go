package semantics

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func project(t *testing.T, doc string) *Obj { t.Helper(); return projectAs(t, "", doc) }

func projectAs(t *testing.T, role, doc string) *Obj {
	t.Helper()
	var s Slim
	var mismatch *json.UnmarshalTypeError
	if err := json.Unmarshal([]byte(doc), &s); err != nil && !errors.As(err, &mismatch) {
		t.Fatal(err)
	}
	return Project(&s, "", role, NewInterner())
}

func TestV2Composite(t *testing.T) {
	o := project(t, `{"apiVersion":"example.org/v1","kind":"XApp",
	 "metadata":{"name":"app","namespace":"team-a","uid":"u1","annotations":{"crossplane.io/paused":"true","secret/annotation":"x"}},
	 "spec":{"crossplane":{"compositionRef":{"name":"c"},"compositionRevisionRef":{"name":"c-1"},
	   "resourceRefs":[{"apiVersion":"s3.aws.m.upbound.io/v1beta1","kind":"Bucket","name":"b"}]}},
	 "status":{"conditions":[{"type":"Synced","status":"True"},{"type":"Ready","status":"False","reason":"Creating","message":"Unready resources: b"}]}}`)
	if len(o.Refs) != 1 || o.Refs[0].Kind != "Bucket" || o.Composition != "c" || o.Revision != "c-1" || !o.Paused {
		t.Errorf("projection: %+v", o)
	}
	if o.State != Unhealthy || o.Summary != "Unready resources: b" {
		t.Errorf("state %v summary %q", o.State, o.Summary)
	}
}

func TestV1CompositeAndClaim(t *testing.T) {
	xr := project(t, `{"apiVersion":"example.org/v1","kind":"XLegacy","metadata":{"name":"x","uid":"u2"},
	 "spec":{"compositionRef":{"name":"c"},"claimRef":{"apiVersion":"example.org/v1","kind":"Legacy","namespace":"team-a","name":"claim"},
	   "resourceRefs":[{"apiVersion":"s3.aws.upbound.io/v1beta1","kind":"Bucket","name":"b"}]},
	 "status":{"conditions":[{"type":"Synced","status":"True"},{"type":"Ready","status":"True"}]}}`)
	if len(xr.Refs) != 1 || xr.ClaimRef == nil || xr.ClaimRef.Namespace != "team-a" || xr.State != Healthy {
		t.Errorf("v1 composite: %+v", xr)
	}
	claim := project(t, `{"apiVersion":"example.org/v1","kind":"Legacy","metadata":{"name":"claim","namespace":"team-a","uid":"u3"},
	 "spec":{"resourceRef":{"apiVersion":"example.org/v1","kind":"XLegacy","name":"x"}}}`)
	if len(claim.Refs) != 1 || claim.Refs[0].Name != "x" || claim.State != Unknown {
		t.Errorf("claim: %+v", claim)
	}
}

func TestManagedResourceDropsPayload(t *testing.T) {
	o := project(t, `{"apiVersion":"s3.aws.upbound.io/v1beta1","kind":"Bucket",
	 "metadata":{"name":"b","uid":"u4","deletionTimestamp":"2026-12-07T10:00:00Z","finalizers":["finalizer.managedresource.crossplane.io"],
	   "annotations":{"crossplane.io/external-name":"b-ext","kubectl.kubernetes.io/last-applied-configuration":"{\"password\":\"hunter2\"}"},
	   "ownerReferences":[{"uid":"u1","controller":true}],"managedFields":[{"manager":"m"}]},
	 "spec":{"forProvider":{"password":"hunter2"},"providerConfigRef":{"name":"default"}},
	 "status":{"atProvider":{"arn":"arn:aws:s3:::b"},"conditions":[{"type":"Synced","status":"False","reason":"ReconcileError","message":"boom"},{"type":"Ready","status":"False"}]}}`)
	if o.Owner != "u1" || o.ExternalName != "b-ext" || o.ProviderConfig != "default" || len(o.Finalizers) != 1 {
		t.Errorf("projection: %+v", o)
	}
	if o.State != Deleting {
		t.Errorf("a deleting object reports %v", o.State)
	}
	b, _ := json.Marshal(o)
	for _, leak := range []string{"hunter2", "arn:aws", "last-applied"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("projection carries %q: %s", leak, b)
		}
	}
}

func TestSyncedMessageWinsOverReady(t *testing.T) {
	o := project(t, `{"metadata":{"uid":"u"},"status":{"conditions":[
	 {"type":"Ready","status":"False","message":"not ready"},{"type":"Synced","status":"False","message":"cannot create"}]}}`)
	if o.Summary != "cannot create" {
		t.Errorf("summary %q", o.Summary)
	}
}

func TestLongMessageIsTruncated(t *testing.T) {
	msg := strings.Repeat("x", 5000)
	o := project(t, `{"metadata":{"uid":"u"},"status":{"conditions":[{"type":"Synced","status":"False","message":"`+msg+`"}]}}`)
	if len(o.Summary) != maxMessage {
		t.Errorf("message length %d", len(o.Summary))
	}
}

func TestComposedKindWithoutConditionsIsNotAProblem(t *testing.T) {
	o := &Obj{Kind: "ConfigMap"}
	if Classify(o, "/configmaps", RoleComposed, NewInterner()); o.State != Healthy {
		t.Errorf("composed ConfigMap = %v", o.State)
	}
	if Classify(o, "p/buckets", RoleManaged, NewInterner()); o.State != Unknown {
		t.Errorf("managed resource without conditions = %v", o.State)
	}
}

func TestNormalizeGroupsTheSameFailure(t *testing.T) {
	a := Normalize(`cannot create bucket-7f3a: RequestID: 9b2c11de77aa01, status 403 at 2026-12-07T10:11:12Z for /subscriptions/0b1f6471-1bf0-4dda-aec3-111122223333/resourceGroups/rg-a/providers/x`, "bucket-7f3a")
	b := Normalize(`cannot create bucket-91cc: RequestID: 77aa019b2c11de, status 403 at 2026-12-07T10:15:40Z for /subscriptions/0b1f6471-1bf0-4dda-aec3-111122223333/resourceGroups/rg-b/providers/y`, "bucket-91cc")
	if a != b {
		t.Errorf("same failure, different text:\n%s\n%s", a, b)
	}
	if c := Normalize("cannot delete bucket-7f3a: status 409", "bucket-7f3a"); c == a || ErrorID(c) == ErrorID(a) {
		t.Error("different failures must stay apart")
	}
	if !strings.Contains(a, "status 403") {
		t.Errorf("the status code is part of the failure: %s", a)
	}
}

func TestCrossplaneKinds(t *testing.T) {
	p := projectAs(t, RoleCore, `{"apiVersion":"pkg.crossplane.io/v1","kind":"Provider","metadata":{"name":"provider-azure-storage","uid":"p"},
	 "spec":{"package":"xpkg.upbound.io/upbound/provider-azure-storage:v2.1.0"},
	 "status":{"currentRevision":"provider-azure-storage-abc","conditions":[{"type":"Installed","status":"True"},{"type":"Healthy","status":"False","message":"post establish runtime hook failed"}]}}`)
	if p.Core.Package != "xpkg.upbound.io/upbound/provider-azure-storage:v2.1.0" || p.Core.CurrentRevision != "provider-azure-storage-abc" || p.State != Unhealthy {
		t.Errorf("provider = %+v, state %v", p.Core, p.State)
	}
	x := projectAs(t, RoleCore, `{"kind":"CompositeResourceDefinition","metadata":{"name":"xapps.example.org","uid":"x",
	   "ownerReferences":[{"kind":"Configuration","name":"platform","uid":"c"}]},
	 "spec":{"group":"example.org","scope":"Namespaced","names":{"kind":"XApp"},"claimNames":{"kind":"App"},
	   "versions":[{"name":"v1alpha1","served":false},{"name":"v1","served":true}]}}`)
	if c := x.Core; c.Group != "example.org" || c.XRKind != "XApp" || c.ClaimKind != "App" || c.Scope != "Namespaced" ||
		len(c.Versions) != 1 || c.Owners[0].Kind != "Configuration" || c.Owners[0].Name != "platform" {
		t.Errorf("xrd = %+v", c)
	}
	c := projectAs(t, RoleCore, `{"kind":"Composition","metadata":{"name":"app","uid":"k"},
	 "spec":{"compositeTypeRef":{"apiVersion":"example.org/v1","kind":"XApp"},"mode":"Pipeline",
	   "pipeline":[{"step":"render","functionRef":{"name":"function-kcl"}},{"step":"ready","functionRef":{"name":"function-auto-ready"}}]}}`)
	if c.Core.For.Kind != "XApp" || len(c.Core.Functions) != 2 || c.Core.Functions[1].Function != "function-auto-ready" {
		t.Errorf("composition = %+v", c.Core)
	}
	u := projectAs(t, RoleCore, `{"kind":"ClusterUsage","metadata":{"name":"u","uid":"u"},
	 "spec":{"reason":"the release needs its cluster","of":{"apiVersion":"eks.aws.upbound.io/v1beta1","kind":"Cluster","resourceRef":{"name":"c1"}},
	   "by":{"apiVersion":"helm.crossplane.io/v1beta1","kind":"Release","resourceRef":{"name":"r1"}}}}`)
	if u.Core.Of.Name != "c1" || u.Core.By.Kind != "Release" || u.Core.Reason == "" {
		t.Errorf("usage = %+v", u.Core)
	}
}

// A composite's own spec fields can share a name with a field read for
// Crossplane's kinds, with another type. That must not cost the object.
func TestUserFieldsThatLookLikeOurs(t *testing.T) {
	o := projectAs(t, RoleComposite, `{"apiVersion":"example.org/v1","kind":"XApp","metadata":{"name":"a","uid":"u"},
	 "spec":{"image":{"repository":"nginx","tag":"1"},"versions":"1.2","scope":3,"mode":["a"],"package":{"x":1},
	   "crossplane":{"compositionRef":{"name":"app"},"resourceRefs":[{"apiVersion":"v1","kind":"ConfigMap","name":"cm"}]}},
	 "status":{"conditions":[{"type":"Ready","status":"True"}]}}`)
	if o.Core != nil || o.Composition != "app" || len(o.Refs) != 1 || o.State != Healthy {
		t.Errorf("composite = %+v", o)
	}
}
