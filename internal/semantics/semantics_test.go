package semantics

import (
	"encoding/json"
	"strings"
	"testing"
)

func project(t *testing.T, doc string) *Obj {
	t.Helper()
	var s Slim
	if err := json.Unmarshal([]byte(doc), &s); err != nil {
		t.Fatal(err)
	}
	return Project(&s, NewInterner())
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
