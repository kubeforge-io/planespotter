package semantics

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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

// The conditions below are what Crossplane writes, taken from its
// apis/*/conditions.go and the reconcilers that set them.
func TestHealthFollowsCrossplane(t *testing.T) {
	cond := func(typ, status, reason string) string {
		return `{"type":"` + typ + `","status":"` + status + `","reason":"` + reason + `","message":"m"}`
	}
	obj := func(apiVersion, kind, spec string, conds ...string) string {
		return `{"apiVersion":"` + apiVersion + `","kind":"` + kind + `","metadata":{"name":"n","uid":"u"},"spec":{` + spec + `},"status":{"conditions":[` + strings.Join(conds, ",") + `]}}`
	}
	const pkg, ext, ops = "pkg.crossplane.io/v1", "apiextensions.crossplane.io/v1alpha1", "ops.crossplane.io/v1alpha1"
	for _, tc := range []struct {
		name, role, json string
		want             State
	}{
		{"active provider revision", RoleCore, obj(pkg, "ProviderRevision", `"desiredState":"Active"`,
			cond("RevisionHealthy", "True", "HealthyPackageRevision"), cond("RuntimeHealthy", "True", "HealthyPackageRevision"), cond("RuntimeActive", "True", "ActiveRuntime")), Healthy},
		{"revision awaiting activation", RoleCore, obj(pkg, "ProviderRevision", `"desiredState":"Active"`,
			cond("RevisionHealthy", "True", "HealthyPackageRevision"), cond("RuntimeHealthy", "True", "HealthyPackageRevision"), cond("RuntimeActive", "False", "AwaitingActivation")), Healthy},
		{"revision whose runtime is down", RoleCore, obj(pkg, "ProviderRevision", `"desiredState":"Active"`,
			cond("RevisionHealthy", "True", "HealthyPackageRevision"), cond("RuntimeHealthy", "False", "UnhealthyPackageRevision")), Unhealthy},
		{"old revision", RoleCore, obj(pkg, "FunctionRevision", `"desiredState":"Inactive"`,
			cond("RevisionHealthy", "True", "HealthyPackageRevision"), cond("RuntimeHealthy", "True", "HealthyPackageRevision")), Inactive},
		{"old revision that failed to stop", RoleCore, obj(pkg, "FunctionRevision", `"desiredState":"Inactive"`,
			cond("RuntimeHealthy", "False", "UnhealthyPackageRevision")), Unhealthy},
		{"revision of Crossplane before 1.17", RoleCore, obj(pkg, "ProviderRevision", `"desiredState":"Active"`, cond("Healthy", "True", "HealthyPackageRevision")), Healthy},
		{"configuration revision", RoleCore, obj(pkg, "ConfigurationRevision", `"desiredState":"Active"`, cond("RevisionHealthy", "True", "HealthyPackageRevision")), Healthy},
		{"lock", RoleCore, obj("pkg.crossplane.io/v1beta1", "Lock", ``, cond("Resolved", "True", "DependencyResolutionSucceeded")), Healthy},
		{"lock that cannot resolve", RoleCore, obj("pkg.crossplane.io/v1beta1", "Lock", ``, cond("Resolved", "False", "DependencyResolutionFailed")), Unhealthy},
		{"lock without status", RoleCore, obj("pkg.crossplane.io/v1beta1", "Lock", ``), Healthy},
		{"runtime config", RoleCore, obj("pkg.crossplane.io/v1beta1", "DeploymentRuntimeConfig", ``), Healthy},
		{"provider installing", RoleCore, obj(pkg, "Provider", ``, cond("Installed", "True", "ActivePackageRevision"), cond("Healthy", "Unknown", "UnknownPackageRevisionHealth")), Healthy},
		{"inactive managed resource definition", RoleCore, obj(ext, "ManagedResourceDefinition", ``, cond("Established", "False", "InactiveManagedResource")), Inactive},
		{"blocked managed resource definition", RoleCore, obj(ext, "ManagedResourceDefinition", ``, cond("Established", "False", "PendingManagedResource")), Unhealthy},
		{"definition that offers no claim", RoleCore, obj("apiextensions.crossplane.io/v1", "CompositeResourceDefinition", ``,
			cond("Established", "True", "WatchingCompositeResource"), cond("Offered", "False", "TerminatingCompositeResourceClaim")), Healthy},
		{"composition revision with a bad pipeline", RoleCore, obj("apiextensions.crossplane.io/v1", "CompositionRevision", ``, cond("ValidPipeline", "False", "MissingCapabilities")), Unhealthy},
		{"operation running", RoleCore, obj(ops, "Operation", ``, cond("Succeeded", "Unknown", "PipelineRunning")), Healthy},
		{"operation failed", RoleCore, obj(ops, "Operation", ``, cond("Succeeded", "False", "PipelineError")), Unhealthy},
		{"paused schedule", RoleCore, obj(ops, "CronOperation", ``, cond("Scheduling", "False", "SchedulePaused")), Healthy},
		{"invalid schedule", RoleCore, obj(ops, "CronOperation", ``, cond("Scheduling", "False", "ScheduleInvalid")), Unhealthy},
		{"managed resource", RoleManaged, obj("s3.aws.m.upbound.io/v1beta1", "Bucket", ``, cond("Synced", "True", "ReconcileSuccess"), cond("Ready", "True", "Available")), Healthy},
		{"managed resource being created", RoleManaged, obj("s3.aws.m.upbound.io/v1beta1", "Bucket", ``, cond("Synced", "True", "ReconcileSuccess")), Unknown},
		{"managed resource not ready", RoleManaged, obj("s3.aws.m.upbound.io/v1beta1", "Bucket", ``, cond("Synced", "True", "ReconcileSuccess"), cond("Ready", "False", "Creating")), Unhealthy},
		{"paused managed resource that was ready", RoleManaged, obj("s3.aws.m.upbound.io/v1beta1", "Bucket", ``, cond("Synced", "False", "ReconcilePaused"), cond("Ready", "True", "Available")), Healthy},
		{"composite whose watch circuit is open", RoleComposite, obj("example.org/v1", "XApp", ``,
			cond("Synced", "True", "ReconcileSuccess"), cond("Ready", "True", "Available"), cond("Responsive", "False", "WatchCircuitOpen")), Healthy},
		{"provider config", RoleProvider, obj("aws.m.upbound.io/v1beta1", "ProviderConfig", ``), Healthy},
	} {
		if got := projectAs(t, tc.role, tc.json).State; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A composite says two things about its parts. "Unready resources" is
// expected while they reconcile and names where to look. "Unsynced
// resources" means Crossplane could not apply one of them, which can block
// for good and may be said nowhere else: that one is an error.
func TestCompositeWaitingIsNotAnErrorButUnsyncedIs(t *testing.T) {
	const xr = `{"apiVersion":"acme.example.org/v1","kind":"XDatabase","metadata":{"uid":"u","name":"db"},"status":{"conditions":[%s]}}`
	waiting := projectAs(t, RoleComposite, fmt.Sprintf(xr,
		`{"type":"Synced","status":"True","reason":"ReconcileSuccess"},
		 {"type":"Ready","status":"False","reason":"Creating","message":"Unready resources: bucket, role, and 3 more"}`))
	if waiting.State != Unhealthy || waiting.ErrorID != "" {
		t.Errorf("waiting for its parts: state %s, error %q; want unhealthy and no error of its own", waiting.State, waiting.ErrorText)
	}
	blocked := projectAs(t, RoleComposite, fmt.Sprintf(xr,
		`{"type":"Synced","status":"False","reason":"ReconcileError","message":"Unsynced resources: bucket"},
		 {"type":"Ready","status":"False","reason":"Creating","message":"Unready resources: bucket"}`))
	if blocked.Summary != "Unsynced resources: bucket" || blocked.ErrorID == "" {
		t.Errorf("could not apply a part: summary %q, error id %q; want the Synced message, counted as an error", blocked.Summary, blocked.ErrorID)
	}
}

// Interned has to name every string Project shares: one it leaves out is
// forgotten by a sweep while objects still have it, and is then held once
// per object again instead of once.
func TestInternedNamesWhatProjectShares(t *testing.T) {
	docs := map[string]string{
		RoleManaged: `{"apiVersion":"s3.aws.upbound.io/v1beta1","kind":"Bucket",
			"metadata":{"name":"b","namespace":"team-a","uid":"u1","labels":{"crossplane.io/claim-name":"shop"},"finalizers":["finalizer.managedresource.crossplane.io"]},
			"spec":{"providerConfigRef":{"name":"default","kind":"ClusterProviderConfig"}},
			"status":{"conditions":[{"type":"Synced","status":"False","reason":"ReconcileError","message":"create failed: access denied"},{"type":"Ready","status":"False","reason":"Creating"}]}}`,
		RoleComposite: `{"apiVersion":"example.org/v1","kind":"XShop","metadata":{"name":"shop-x","uid":"u2"},
			"spec":{"compositionRef":{"name":"shops"},"compositionRevisionRef":{"name":"shops-abc"},"compositionUpdatePolicy":"Manual",
				"claimRef":{"apiVersion":"example.org/v1","kind":"Shop","namespace":"team-a","name":"shop"},
				"resourceRefs":[{"apiVersion":"s3.aws.upbound.io/v1beta1","kind":"Bucket","name":"b"}]}}`,
		RoleCore: `{"apiVersion":"apiextensions.crossplane.io/v1","kind":"Composition","metadata":{"name":"shops","uid":"u3",
				"labels":{"pkg.crossplane.io/package":"platform","crossplane.io/composition-name":"shops"},
				"ownerReferences":[{"kind":"ConfigurationRevision","name":"platform-1","uid":"o1","controller":true}]},
			"spec":{"package":"xpkg.example.org/platform:v1","desiredState":"Active","group":"example.org","scope":"Namespaced","mode":"Pipeline",
				"names":{"kind":"XShop"},"claimNames":{"kind":"Shop"},"versions":[{"name":"v1","served":true}],
				"compositeTypeRef":{"apiVersion":"example.org/v1","kind":"XShop"},
				"pipeline":[{"step":"render","functionRef":{"name":"function-go-templating"}}],
				"of":{"apiVersion":"ec2.aws.upbound.io/v1beta1","kind":"VPC","resourceRef":{"name":"vpc","namespace":"net"}},
				"by":{"apiVersion":"eks.aws.upbound.io/v1beta1","kind":"Cluster","resourceRef":{"name":"eks"}}},
			"status":{"currentRevision":"platform-1"}}`,
	}
	for role, doc := range docs {
		var s Slim
		if err := json.Unmarshal([]byte(doc), &s); err != nil {
			t.Fatal(err)
		}
		in := NewInterner()
		o := Project(&s, "", role, in)
		before := in.Len()
		in.Sweep(func(mark func(string)) { o.Interned(mark) })
		if after := in.Len(); after != before || before < 5 {
			t.Errorf("%s: %d of %d shared strings are named by Interned", role, after, before)
		}
		in.Sweep(func(func(string)) {})
		if in.Len() != 0 {
			t.Errorf("%s: %d strings are kept that nothing has", role, in.Len())
		}
	}
}

// ownStrings are the string fields an object does not share with others:
// what is its own (a name, a UID, a message), and what it is handed rather
// than given by an Interner (the kind's ID, its role, its provider).
var ownStrings = map[string]bool{
	"Obj.UID": true, "Obj.KindID": true, "Obj.Role": true, "Obj.Name": true, "Obj.ResourceVersion": true,
	"Obj.Owner": true, "Obj.ExternalName": true, "Obj.Config": true, "Obj.Summary": true, "Obj.Provider": true,
	"Cond.Message": true, "Ref.Name": true, "Core.Reason": true, "Owner.UID": true,
}

// fillStrings gives every string under v a value of its own and reports it
// with the field it is in, as Type.Field. Pointers are set and slices get
// one element, so that no field is left out for being empty.
func fillStrings(v reflect.Value, field string, n *int, found func(field, value string)) {
	switch v.Kind() {
	case reflect.String:
		*n++
		s := fmt.Sprint(field, "#", *n)
		v.SetString(s)
		found(field, s)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillStrings(v.Elem(), field, n, found)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillStrings(v.Index(0), field, n, found)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fillStrings(v.Field(i), v.Type().Name()+"."+v.Type().Field(i).Name, n, found)
		}
	}
}

// Every string field of an object is either its own or named by Interned.
// A field added to Obj, Core or what they hold fails this until it is put
// in one place or the other, so Interned cannot fall behind Project unseen:
// a shared string it does not name is forgotten by a sweep while in use.
func TestEveryStringIsOwnOrInterned(t *testing.T) {
	var o Obj
	want := map[string]string{}
	n := 0
	fillStrings(reflect.ValueOf(&o).Elem(), "", &n, func(field, value string) {
		if !ownStrings[field] {
			want[value] = field
		}
	})
	if len(want) < 30 {
		t.Fatalf("only %d shared strings found: the walk does not reach the fields", len(want))
	}
	o.Interned(func(s string) {
		if _, ok := want[s]; !ok && s != "" {
			t.Errorf("Interned names %q, which is listed as the object's own", s)
		}
		delete(want, s)
	})
	for _, field := range want {
		t.Errorf("%s is neither named by Interned nor listed as the object's own", field)
	}
}
