package main

import (
	"fmt"
	"strings"
	"time"
)

// The fixture is one small platform, complete enough that every page has
// something to show and every state the UI distinguishes occurs at least
// once. The tests assert on its names and counts, so a change here is a
// change to them.
//
//	Packages   provider-aws (healthy, one old revision), provider-gcp (not
//	           healthy), two functions, one configuration, the Lock
//	APIs       XDatabase with two compositions (one calls a function that
//	           is not installed), XCache with no composition at all.
//	           xdatabase-aws has two revisions; its composites are spread
//	           over both, and one names a revision that is gone
//	Configs    one ClusterProviderConfig for aws; none for gcp, so every
//	           gcp resource points at a config that does not exist
//	Kinds      Bucket exists in two groups (aws and gcp); Workspace may not
//	           be read; a function's input schema must never be asked for
//	Workload   XDatabases in team-a, team-b and team-c, each composing
//	           managed resources: healthy, failing in two distinct ways,
//	           still being created, paused, and being deleted

const crds = "/apis/apiextensions.k8s.io/v1/customresourcedefinitions"

var start = time.Now()

func ago(hours float64) string {
	return start.Add(-time.Duration(hours * float64(time.Hour))).UTC().Format(time.RFC3339)
}

func cond(typ, status, reason, msg string, hoursAgo float64) obj {
	c := obj{"type": typ, "status": status, "reason": reason, "lastTransitionTime": ago(hoursAgo)}
	if msg != "" {
		c["message"] = msg
	}
	return c
}

type builder struct {
	s     *server
	paths map[string]string // apiVersion/Kind -> collection path
	uids  int
}

// kind registers a kind: its CRD, and an empty collection to serve.
func (b *builder) kind(group, version, kind, plural string, namespaced bool, owner string, categories ...string) string {
	path := "/apis/" + group + "/" + version + "/" + plural
	scope := "Cluster"
	if namespaced {
		scope = "Namespaced"
	}
	meta := obj{"name": plural + "." + group, "uid": "crd-" + plural + "." + group, "resourceVersion": "1", "creationTimestamp": ago(720)}
	if owner != "" {
		k, n, _ := strings.Cut(owner, "/")
		meta["ownerReferences"] = []obj{{"apiVersion": "pkg.crossplane.io/v1", "kind": k, "name": n, "uid": "uid-" + n}}
	}
	b.s.lists[crds] = append(b.s.lists[crds], obj{
		"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": meta,
		"spec": obj{"group": group, "scope": scope,
			"names":    obj{"kind": kind, "plural": plural, "categories": categories},
			"versions": []obj{{"name": version, "served": true, "storage": true}}},
		"status": obj{"conditions": []obj{{"type": "Established", "status": "True"}}},
	})
	b.s.lists[path] = []obj{}
	b.paths[group+"/"+version+"/"+kind] = path
	return path
}

// put adds one object to its kind's collection and returns its UID.
func (b *builder) put(apiVersion, kind, ns, name string, hoursOld float64, meta, spec obj, conds ...obj) string {
	path, ok := b.paths[apiVersion+"/"+kind]
	if !ok {
		panic("no kind registered for " + apiVersion + " " + kind)
	}
	b.uids++
	uid := "uid-" + name
	if ns != "" {
		uid = "uid-" + ns + "-" + name
	}
	m := obj{"name": name, "uid": uid, "resourceVersion": fmt.Sprint(100 + b.uids), "creationTimestamp": ago(hoursOld), "generation": 1}
	if ns != "" {
		m["namespace"] = ns
	}
	for k, v := range meta {
		m[k] = v
	}
	o := obj{"apiVersion": apiVersion, "kind": kind, "metadata": m}
	if spec != nil {
		o["spec"] = spec
	}
	if len(conds) > 0 {
		o["status"] = obj{"conditions": conds}
	}
	b.s.lists[path] = append(b.s.lists[path], o)
	return uid
}

func ownedBy(kind, name string) obj {
	return obj{"ownerReferences": []obj{{"apiVersion": "pkg.crossplane.io/v1", "kind": kind, "name": name, "uid": "uid-" + name, "controller": true}}}
}

// The two ways managed resources fail in this fixture. Each carries
// identifiers that differ per resource, which the Errors page strips.
const (
	denied = `create failed: cannot create Bucket: operation error S3: CreateBucket, https response error StatusCode: 403, RequestID: %s, api error AccessDenied: User: arn:aws:sts::040334744332:assumed-role/crossplane-provider-aws/%s is not authorized to perform: s3:CreateBucket`
	quota  = `observe failed: cannot run refresh: googleapi: Error 429: Quota exceeded for quota metric 'Read requests' and limit 'Read requests per minute' of service 'storage.googleapis.com' for consumer 'project_number:%s'`
)

func fixture(s *server) {
	b := &builder{s: s, paths: map[string]string{}}
	s.lists[crds] = []obj{}
	const pkg, ext, plat = "pkg.crossplane.io", "apiextensions.crossplane.io", "platform.example.org"

	// ---- kinds ----
	for _, k := range []string{"Provider", "Function", "Configuration"} {
		b.kind(pkg, "v1", k, strings.ToLower(k)+"s", false, "")
		b.kind(pkg, "v1", k+"Revision", strings.ToLower(k)+"revisions", false, "")
	}
	b.kind(pkg, "v1beta1", "Lock", "locks", false, "")
	b.kind(ext, "v2", "CompositeResourceDefinition", "compositeresourcedefinitions", false, "")
	b.kind(ext, "v1", "Composition", "compositions", false, "")
	b.kind(ext, "v1", "CompositionRevision", "compositionrevisions", false, "")
	b.kind(ext, "v1alpha1", "ManagedResourceDefinition", "managedresourcedefinitions", false, "")
	b.kind("protection.crossplane.io", "v1beta1", "ClusterUsage", "clusterusages", false, "")
	// What provider-aws brings. Its configs live in its base group.
	// Upbound's providers mark their configs "providerconfig", not
	// "provider" as the upjet template does. The usages carry the same
	// category and are never followed.
	b.kind("aws.m.example.org", "v1beta1", "ClusterProviderConfig", "clusterproviderconfigs", false, "Provider/provider-aws", "crossplane", "providerconfig", "aws")
	b.kind("aws.m.example.org", "v1beta1", "ProviderConfigUsage", "providerconfigusages", true, "Provider/provider-aws", "crossplane", "providerconfig", "aws")
	b.kind("s3.aws.m.example.org", "v1beta1", "Bucket", "buckets", true, "Provider/provider-aws", "crossplane", "managed", "aws")
	b.kind("iam.aws.m.example.org", "v1beta1", "Role", "roles", true, "Provider/provider-aws", "crossplane", "managed", "aws")
	// provider-gcp has a Bucket too, and no kind of config at all.
	b.kind("storage.gcp.m.example.org", "v1beta1", "Bucket", "buckets", true, "Provider/provider-gcp", "crossplane", "managed", "gcp")
	// A managed kind the "cluster" will not let Planespotter read.
	s.forbidden[b.kind("tf.example.org", "v1beta1", "Workspace", "workspaces", false, "", "crossplane", "managed", "tf")] = true
	// The schema of a function's input. No object of it ever exists, and
	// asking for it is a mistake: nobody is granted access to it.
	b.kind("gotemplating.fn.crossplane.io", "v1beta1", "GoTemplate", "gotemplates", false, "Function/function-go-templating")
	// The composite kind XDatabase's definition creates.
	b.kind(plat, "v1", "XDatabase", "xdatabases", true, "", "composite")

	// ---- packages ----
	healthy := func(typ string) obj { return cond(typ, "True", "HealthyPackageRevision", "", 200) }
	b.put(pkg+"/v1", "Provider", "", "provider-aws", 720, nil, obj{"package": "xpkg.example.org/acme/provider-aws:v2.1.0"},
		cond("Installed", "True", "ActivePackageRevision", "", 200), healthy("Healthy"))
	s.lists[b.paths[pkg+"/v1/Provider"]][0]["status"].(obj)["currentRevision"] = "provider-aws-abc123"
	b.put(pkg+"/v1", "Provider", "", "provider-gcp", 720, nil, obj{"package": "xpkg.example.org/acme/provider-gcp:v1.4.0"},
		cond("Installed", "True", "ActivePackageRevision", "", 200),
		cond("Healthy", "False", "UnhealthyPackageRevision", "post establish runtime hook failed for package: provider package deployment is unavailable with message: Deployment does not have minimum availability.", 30))
	s.lists[b.paths[pkg+"/v1/Provider"]][1]["status"].(obj)["currentRevision"] = "provider-gcp-def456"
	rev := func(kind, parent, name, state string, n int, conds ...obj) {
		m := ownedBy(kind, parent)
		m["labels"] = obj{"pkg.crossplane.io/package": parent}
		b.put(pkg+"/v1", kind+"Revision", "", name, 200, m, obj{"image": "xpkg.example.org/acme/" + parent + ":v" + fmt.Sprint(n), "desiredState": state, "revision": n}, conds...)
	}
	rev("Provider", "provider-aws", "provider-aws-abc123", "Active", 2, healthy("RevisionHealthy"), healthy("RuntimeHealthy"), cond("RuntimeActive", "True", "ActiveRuntime", "", 200))
	rev("Provider", "provider-aws", "provider-aws-000old", "Inactive", 1, healthy("RevisionHealthy"), healthy("RuntimeHealthy"))
	rev("Provider", "provider-gcp", "provider-gcp-def456", "Active", 1, healthy("RevisionHealthy"),
		cond("RuntimeHealthy", "False", "UnhealthyPackageRevision", "provider package deployment is unavailable with message: Deployment does not have minimum availability.", 30))
	for _, f := range []string{"function-go-templating", "function-auto-ready"} {
		b.put(pkg+"/v1", "Function", "", f, 720, nil, obj{"package": "xpkg.example.org/acme/" + f + ":v0.9.0"},
			cond("Installed", "True", "ActivePackageRevision", "", 200), healthy("Healthy"))
		rev("Function", f, f+"-111aaa", "Active", 1, healthy("RevisionHealthy"), healthy("RuntimeHealthy"))
	}
	b.put(pkg+"/v1", "Configuration", "", "platform", 720, nil, obj{"package": "xpkg.example.org/acme/platform:v1.0.0"},
		cond("Installed", "True", "ActivePackageRevision", "", 200), healthy("Healthy"))
	rev("Configuration", "platform", "platform-222bbb", "Active", 1, healthy("RevisionHealthy"))
	b.put(pkg+"/v1beta1", "Lock", "", "lock", 720, nil, nil, cond("Resolved", "True", "DependencyResolutionSucceeded", "", 200))

	// ---- APIs ----
	installed := ownedBy("Configuration", "platform")
	xrd := func(kind, plural string) {
		b.put(ext+"/v2", "CompositeResourceDefinition", "", plural+"."+plat, 700, installed,
			obj{"group": plat, "scope": "Namespaced", "names": obj{"kind": kind, "plural": plural}, "versions": []obj{{"name": "v1", "served": true, "referenceable": true}}},
			cond("Established", "True", "WatchingCompositeResource", "", 700))
	}
	xrd("XDatabase", "xdatabases")
	xrd("XCache", "xcaches") // nothing implements it
	template := obj{"apiVersion": "gotemplating.fn.crossplane.io/v1beta1", "kind": "GoTemplate", "source": "Inline",
		"inline": obj{"template": "apiVersion: s3.aws.m.example.org/v1beta1\nkind: Bucket\nmetadata:\n  name: {{ .observed.composite.resource.metadata.name }}-data\n"}}
	composition := func(name string, revisions int, steps ...obj) {
		m := obj{"ownerReferences": installed["ownerReferences"]}
		spec := obj{"compositeTypeRef": obj{"apiVersion": plat + "/v1", "kind": "XDatabase"}, "mode": "Pipeline", "pipeline": steps}
		b.put(ext+"/v1", "Composition", "", name, 600, m, spec)
		for n := 1; n <= revisions; n++ {
			b.put(ext+"/v1", "CompositionRevision", "", fmt.Sprintf("%s-rev%d", name, n), float64(600/n), obj{"labels": obj{"crossplane.io/composition-name": name}},
				obj{"revision": n, "compositeTypeRef": spec["compositeTypeRef"], "mode": "Pipeline", "pipeline": steps},
				cond("ValidPipeline", "True", "ValidPipeline", "", float64(600/n)))
		}
	}
	// xdatabase-aws was changed once: rev2 is current, and not every
	// composite has moved to it.
	composition("xdatabase-aws", 2,
		obj{"step": "render", "functionRef": obj{"name": "function-go-templating"}, "input": template},
		obj{"step": "ready", "functionRef": obj{"name": "function-auto-ready"}})
	composition("xdatabase-gcp", 1,
		obj{"step": "render", "functionRef": obj{"name": "function-go-templating"}, "input": template},
		obj{"step": "ready", "functionRef": obj{"name": "function-auto-redy"}}) // a typo: not installed
	mrd := func(name, state string, c obj) {
		b.put(ext+"/v1alpha1", "ManagedResourceDefinition", "", name, 700, ownedBy("ProviderRevision", "provider-aws-abc123"), obj{"group": "s3.aws.m.example.org", "state": state}, c)
	}
	mrd("buckets.s3.aws.m.example.org", "Active", cond("Established", "True", "EstablishedManagedResource", "", 700))
	mrd("objects.s3.aws.m.example.org", "Inactive", cond("Established", "False", "InactiveManagedResource", "", 700))
	b.put("aws.m.example.org/v1beta1", "ClusterProviderConfig", "", "default", 700, nil, obj{"credentials": obj{"source": "IRSA"}})

	// ---- workload ----
	awsCfg := obj{"kind": "ClusterProviderConfig", "name": "default"}
	gcpCfg := obj{"kind": "ClusterProviderConfig", "name": "default"} // gcp has none: this points at nothing
	ok := []obj{cond("Synced", "True", "ReconcileSuccess", "", 40), cond("Ready", "True", "Available", "", 40)}
	type part struct {
		apiVersion, kind, suffix string
		cfg                      obj
		conds                    []obj
		meta                     obj
	}
	aws := func(kind, suffix string, conds []obj) part {
		g := map[string]string{"Bucket": "s3", "Role": "iam"}[kind]
		return part{g + ".aws.m.example.org/v1beta1", kind, suffix, awsCfg, conds, nil}
	}
	gcp := func(suffix string, conds []obj) part {
		return part{"storage.gcp.m.example.org/v1beta1", "Bucket", suffix, gcpCfg, conds, nil}
	}
	n := 0
	xdb := func(ns, name, comp string, ready bool, hoursOld float64, parts ...part) string {
		refs := []obj{}
		xrUID := "uid-" + ns + "-" + name
		for _, p := range parts {
			n++
			m := obj{"ownerReferences": []obj{{"apiVersion": plat + "/v1", "kind": "XDatabase", "name": name, "uid": xrUID, "controller": true}},
				"annotations": obj{"crossplane.io/external-name": name + "-" + p.suffix + fmt.Sprintf("-%04x", 4096+n*37)},
				"labels":      obj{"crossplane.io/composite": name}}
			for k, v := range p.meta {
				if k == "annotations" {
					for ak, av := range v.(obj) {
						m["annotations"].(obj)[ak] = av
					}
					continue
				}
				m[k] = v
			}
			b.put(p.apiVersion, p.kind, ns, name+"-"+p.suffix, hoursOld, m, obj{"providerConfigRef": p.cfg, "forProvider": obj{"region": "eu-west-1"}}, p.conds...)
			refs = append(refs, obj{"apiVersion": p.apiVersion, "kind": p.kind, "name": name + "-" + p.suffix})
		}
		r := cond("Ready", "True", "Available", "", 40)
		if !ready {
			r = cond("Ready", "False", "Unavailable", "", 3)
		}
		// Composites follow their composition to its newest revision,
		// except: billing has not been reconciled since the change, reports
		// is told to stay, and shard-4 names a revision that was removed.
		xp := obj{"compositionRef": obj{"name": comp}, "compositionRevisionRef": obj{"name": comp + "-rev2"}, "resourceRefs": refs}
		switch name {
		case "search":
			xp["compositionRevisionRef"] = obj{"name": comp + "-rev1"} // xdatabase-gcp has one revision
		case "billing":
			xp["compositionRevisionRef"] = obj{"name": comp + "-rev1"}
		case "reports":
			xp["compositionRevisionRef"], xp["compositionUpdatePolicy"] = obj{"name": comp + "-rev1"}, "Manual"
		case "shard-4":
			xp["compositionRevisionRef"] = obj{"name": comp + "-rev0"}
		}
		return b.put(plat+"/v1", "XDatabase", ns, name, hoursOld, nil,
			obj{"crossplane": xp, "size": "small"},
			cond("Synced", "True", "ReconcileSuccess", "", 40), r)
	}
	failing := func(msg string, a ...any) []obj {
		return []obj{cond("Synced", "False", "ReconcileError", fmt.Sprintf(msg, a...), 3), cond("Ready", "False", "Creating", "", 3)}
	}
	waiting := []obj{cond("Synced", "True", "ReconcileSuccess", "", 3), cond("Ready", "False", "Unavailable", "", 3)}

	xdb("team-a", "orders", "xdatabase-aws", true, 300, aws("Bucket", "data", ok), aws("Bucket", "backup", ok), aws("Role", "access", ok))
	xdb("team-a", "billing", "xdatabase-aws", false, 5,
		aws("Bucket", "data", failing(denied, "IJ95552FJSH8ET8D", "57f5cfb9-585d")),
		aws("Bucket", "backup", failing(denied, "QK11872MMZP2AA1C", "8e42-11caac817f79")),
		aws("Role", "access", waiting))
	xdb("team-b", "search", "xdatabase-gcp", false, 50, gcp("index", failing(quota, "771203948812")), aws("Bucket", "logs", ok))
	xdb("team-b", "reports", "xdatabase-aws", true, 400, aws("Bucket", "data", ok), aws("Bucket", "archive", ok), aws("Role", "access", ok))
	// A resource that has synced but not yet said it is ready, one that is
	// paused, and one that is being deleted.
	xdb("team-c", "staging", "xdatabase-aws", true, 1,
		aws("Bucket", "data", []obj{cond("Synced", "True", "ReconcileSuccess", "", 0.1)}),
		part{"s3.aws.m.example.org/v1beta1", "Bucket", "frozen", awsCfg, []obj{cond("Synced", "False", "ReconcilePaused", "", 20), cond("Ready", "True", "Available", "", 100)},
			obj{"annotations": obj{"crossplane.io/paused": "true"}}},
		part{"iam.aws.m.example.org/v1beta1", "Role", "old", awsCfg, ok, obj{"deletionTimestamp": ago(0.5), "finalizers": []string{"finalizer.managedresource.crossplane.io"}}})
	for i := 1; i <= 4; i++ {
		xdb("team-c", fmt.Sprintf("shard-%d", i), "xdatabase-aws", true, 200, aws("Bucket", "data", ok), aws("Role", "access", ok))
	}

	b.put("protection.crossplane.io/v1beta1", "ClusterUsage", "", "keep-orders-data", 300, nil,
		obj{"reason": "the orders database still reads from it",
			"of": obj{"apiVersion": "s3.aws.m.example.org/v1beta1", "kind": "Bucket", "resourceRef": obj{"name": "orders-data", "namespace": "team-a"}},
			"by": obj{"apiVersion": plat + "/v1", "kind": "XDatabase", "resourceRef": obj{"name": "orders", "namespace": "team-a"}}},
		cond("Ready", "True", "Available", "", 300))

	// ---- events ----
	event := func(ns, uid, typ, reason, msg string, count int) {
		s.events = append(s.events, obj{"metadata": obj{"name": fmt.Sprintf("ev-%d", len(s.events)), "namespace": ns},
			"involvedObject": obj{"uid": uid}, "type": typ, "reason": reason, "message": msg, "count": count,
			"firstTimestamp": ago(3), "lastTimestamp": ago(0.1), "source": obj{"component": "managed/bucket.s3.aws.m.example.org"}})
	}
	event("team-a", "uid-team-a-billing-data", "Warning", "CannotCreateExternalResource", "cannot create Bucket: AccessDenied", 41)
	event("team-a", "uid-team-a-billing-data", "Normal", "CreatedExternalResource", "Successfully requested creation of external resource", 1)
	event("default", "uid-provider-gcp", "Warning", "UnhealthyPackageRevision", "provider package deployment is unavailable", 9)
}
