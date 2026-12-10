package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// The demo is a platform of a believable size and shape, for the pictures
// in the README: a dozen providers, six APIs, eight teams, about a thousand
// managed resources, nearly all of them well. No test reads it, so it can
// change whenever the pictures should. `make screenshots` draws them.
//
// What is wrong in it, on purpose:
//
//   - four buckets in team-data may not be created (the same error four
//     times, two hours old), so their composites are not ready;
//   - two instances of one cluster in team-ml ran into a quota last night;
//   - three queues in team-web name a provider config that does not exist;
//   - a few resources were created minutes ago and are not ready yet, one
//     is paused and one is being deleted.
func demo(s *server) {
	b := &builder{s: s, paths: map[string]string{}}
	s.lists[crds] = []obj{}
	r := rand.New(rand.NewSource(11))
	const pkg, ext, plat = "pkg.crossplane.io", "apiextensions.crossplane.io", "platform.acme.io"

	for _, k := range []string{"Provider", "Function", "Configuration"} {
		b.kind(pkg, "v1", k, strings.ToLower(k)+"s", false, "")
		b.kind(pkg, "v1", k+"Revision", strings.ToLower(k)+"revisions", false, "")
	}
	b.kind(pkg, "v1beta1", "Lock", "locks", false, "")
	b.kind(ext, "v2", "CompositeResourceDefinition", "compositeresourcedefinitions", false, "")
	b.kind(ext, "v1", "Composition", "compositions", false, "")
	b.kind(ext, "v1", "CompositionRevision", "compositionrevisions", false, "")

	// ---- providers, with the kinds each brings ----
	plural := func(kind string) string {
		k := strings.ToLower(kind)
		if strings.HasSuffix(k, "y") {
			return k[:len(k)-1] + "ies"
		}
		return k + "s"
	}
	healthy := func(typ string) obj { return cond(typ, "True", "HealthyPackageRevision", "", 900) }
	type provider struct {
		name, version, group, family string
		kinds                        []string
	}
	providers := []provider{
		{"provider-aws-ec2", "v2.4.0", "ec2.aws.m.upbound.io", "aws", []string{"SecurityGroup", "SecurityGroupRule"}},
		{"provider-aws-iam", "v2.4.0", "iam.aws.m.upbound.io", "aws", []string{"Role", "Policy", "RolePolicyAttachment"}},
		{"provider-aws-rds", "v2.4.0", "rds.aws.m.upbound.io", "aws", []string{"Instance", "SubnetGroup", "ParameterGroup"}},
		{"provider-aws-s3", "v2.4.0", "s3.aws.m.upbound.io", "aws", []string{"Bucket", "BucketPolicy", "BucketVersioning"}},
		{"provider-aws-sqs", "v2.4.0", "sqs.aws.m.upbound.io", "aws", []string{"Queue"}},
		{"provider-azure-network", "v2.8.0", "network.azure.m.upbound.io", "azure", []string{"VirtualNetwork", "Subnet", "SecurityGroup"}},
		{"provider-azure-storage", "v2.8.0", "storage.azure.m.upbound.io", "azure", []string{"Account", "Container"}},
		{"provider-gcp-compute", "v2.6.0", "compute.gcp.m.upbound.io", "gcp", []string{"Network", "Subnetwork", "Instance", "Disk"}},
		{"provider-kubernetes", "v1.2.0", "kubernetes.m.crossplane.io", "kubernetes", []string{"Object"}},
		{"provider-helm", "v1.1.0", "helm.m.crossplane.io", "helm", []string{"Release"}},
		{"provider-github", "v0.19.0", "repo.github.m.upbound.io", "github", []string{"Repository", "BranchProtection"}},
	}
	group := map[string]string{} // family/Kind -> apiVersion
	configured := map[string]bool{}
	for _, p := range providers {
		b.put(pkg+"/v1", "Provider", "", p.name, 2000, nil, obj{"package": "xpkg.upbound.io/upbound/" + p.name + ":" + p.version},
			cond("Installed", "True", "ActivePackageRevision", "", 900), healthy("Healthy"))
		list := s.lists[b.paths[pkg+"/v1/Provider"]]
		list[len(list)-1]["status"].(obj)["currentRevision"] = p.name + "-4f1c9e2ab7d0"
		m := ownedBy("Provider", p.name)
		m["labels"] = obj{"pkg.crossplane.io/package": p.name}
		b.put(pkg+"/v1", "ProviderRevision", "", p.name+"-4f1c9e2ab7d0", 900, m, obj{"image": "xpkg.upbound.io/upbound/" + p.name + ":" + p.version, "desiredState": "Active", "revision": 3},
			healthy("RevisionHealthy"), healthy("RuntimeHealthy"), cond("RuntimeActive", "True", "ActiveRuntime", "", 900))
		for _, k := range p.kinds {
			b.kind(p.group, "v1beta1", k, plural(k), true, "Provider/"+p.name, "crossplane", "managed", p.family)
			group[p.family+"/"+k] = p.group + "/v1beta1"
		}
		// One kind of config per family, in the family's base group.
		base := p.group[strings.Index(p.group, ".")+1:]
		if p.family == "kubernetes" || p.family == "helm" {
			base = p.group
		}
		if !configured[base] {
			configured[base] = true
			cat := "providerconfig"
			if strings.HasSuffix(base, "crossplane.io") {
				cat = "provider"
			}
			b.kind(base, "v1beta1", "ClusterProviderConfig", "clusterproviderconfigs", false, "Provider/"+p.name, "crossplane", cat, p.family)
			b.put(base+"/v1beta1", "ClusterProviderConfig", "", "default", 2000, obj{"uid": "uid-config-" + p.family}, obj{"credentials": obj{"source": "InjectedIdentity"}})
		}
	}
	for _, f := range []string{"function-go-templating", "function-patch-and-transform", "function-auto-ready"} {
		b.put(pkg+"/v1", "Function", "", f, 2000, nil, obj{"package": "xpkg.crossplane.io/crossplane-contrib/" + f + ":v0.11.0"},
			cond("Installed", "True", "ActivePackageRevision", "", 900), healthy("Healthy"))
		m := ownedBy("Function", f)
		m["labels"] = obj{"pkg.crossplane.io/package": f}
		b.put(pkg+"/v1", "FunctionRevision", "", f+"-9a3d51c07e62", 900, m, obj{"image": "xpkg.crossplane.io/crossplane-contrib/" + f + ":v0.11.0", "desiredState": "Active", "revision": 2},
			healthy("RevisionHealthy"), healthy("RuntimeHealthy"))
	}
	b.put(pkg+"/v1", "Configuration", "", "acme-platform", 2000, nil, obj{"package": "registry.acme.io/platform/configuration:v3.2.0"},
		cond("Installed", "True", "ActivePackageRevision", "", 400), healthy("Healthy"))
	b.put(pkg+"/v1beta1", "Lock", "", "lock", 2000, nil, nil, cond("Resolved", "True", "DependencyResolutionSucceeded", "", 400))

	// ---- APIs: what a team asks for, and what it is made of ----
	type part struct{ family, kind, suffix string }
	type api struct {
		kind, composition string
		parts             []part
	}
	apis := []api{
		{"XDatabase", "xdatabase-aws-postgres", []part{{"aws", "Instance", "db"}, {"aws", "SubnetGroup", "subnets"}, {"aws", "ParameterGroup", "params"}, {"aws", "SecurityGroup", "db-access"}, {"aws", "SecurityGroupRule", "ingress"}, {"aws", "Role", "monitoring"}}},
		{"XBucket", "xbucket-aws", []part{{"aws", "Bucket", "bucket"}, {"aws", "BucketPolicy", "policy"}, {"aws", "BucketVersioning", "versioning"}, {"aws", "Policy", "access"}}},
		{"XQueue", "xqueue-aws", []part{{"aws", "Queue", "queue"}, {"aws", "Role", "consumer"}, {"aws", "RolePolicyAttachment", "consumer-policy"}}},
		{"XNetwork", "xnetwork-azure", []part{{"azure", "VirtualNetwork", "vnet"}, {"azure", "Subnet", "apps"}, {"azure", "Subnet", "data"}, {"azure", "SecurityGroup", "nsg"}, {"azure", "Account", "flowlogs"}, {"azure", "Container", "flowlogs-archive"}}},
		{"XCluster", "xcluster-gcp", []part{{"gcp", "Network", "net"}, {"gcp", "Subnetwork", "nodes"}, {"gcp", "Instance", "node-a"}, {"gcp", "Instance", "node-b"}, {"gcp", "Disk", "data-a"}, {"gcp", "Disk", "data-b"}, {"kubernetes", "Object", "namespace"}, {"helm", "Release", "ingress"}}},
		{"XRepository", "xrepository-github", []part{{"github", "Repository", "repo"}, {"github", "BranchProtection", "main"}}},
	}
	installed := ownedBy("Configuration", "acme-platform")
	template := obj{"apiVersion": "gotemplating.fn.crossplane.io/v1beta1", "kind": "GoTemplate", "source": "Inline",
		"inline": obj{"template": "apiVersion: s3.aws.m.upbound.io/v1beta1\nkind: Bucket\nmetadata:\n  name: {{ .observed.composite.resource.metadata.name }}-bucket\nspec:\n  forProvider:\n    region: {{ .observed.composite.resource.spec.region }}\n"}}
	for _, a := range apis {
		pl := plural(a.kind)
		b.kind(plat, "v1", a.kind, pl, true, "", "composite")
		b.put(ext+"/v2", "CompositeResourceDefinition", "", pl+"."+plat, 1800, installed,
			obj{"group": plat, "scope": "Namespaced", "names": obj{"kind": a.kind, "plural": pl}, "versions": []obj{{"name": "v1", "served": true, "referenceable": true}}},
			cond("Established", "True", "WatchingCompositeResource", "", 1800))
		steps := []obj{
			{"step": "render", "functionRef": obj{"name": "function-go-templating"}, "input": template},
			{"step": "defaults", "functionRef": obj{"name": "function-patch-and-transform"}},
			{"step": "ready", "functionRef": obj{"name": "function-auto-ready"}},
		}
		spec := obj{"compositeTypeRef": obj{"apiVersion": plat + "/v1", "kind": a.kind}, "mode": "Pipeline", "pipeline": steps}
		b.put(ext+"/v1", "Composition", "", a.composition, 1800, obj{"ownerReferences": installed["ownerReferences"]}, spec)
		for n := 1; n <= 2; n++ {
			b.put(ext+"/v1", "CompositionRevision", "", fmt.Sprintf("%s-%07x", a.composition, 0x3a1f00+n*0x51d), float64(1800/n), obj{"labels": obj{"crossplane.io/composition-name": a.composition}},
				obj{"revision": n, "compositeTypeRef": spec["compositeTypeRef"], "mode": "Pipeline", "pipeline": steps}, cond("ValidPipeline", "True", "ValidPipeline", "", float64(1800/n)))
		}
	}

	// ---- workload ----
	// When a resource last changed: most settled weeks ago, and a share of
	// them within the last day, mostly in working hours, the way a
	// platform that is being used looks.
	settled := func() float64 {
		if r.Intn(100) < 34 {
			h := []float64{0.2, 1.1, 1.5, 2.5, 2.8, 3.2, 3.6, 4.4, 5.1, 5.5, 6.3, 7.6, 8.2, 9.4, 10.7, 12.1, 13.5, 15.8, 17.3, 19.2, 20.4, 22.6}[r.Intn(22)]
			return h + r.Float64()*0.9
		}
		return 30 + r.Float64()*900
	}
	type fault struct {
		conds []obj
		cfg   string
		meta  obj
	}
	n := 0
	// waiting is how many hours ago the composite stopped being ready, or 0.
	compose := func(ns, name string, a api, age, waiting float64, faults map[string]fault) {
		ready := waiting == 0
		refs := []obj{}
		since := settled()
		for _, p := range a.parts {
			n++
			av := group[p.family+"/"+p.kind]
			mr := name + "-" + p.suffix
			m := obj{"ownerReferences": []obj{{"apiVersion": plat + "/v1", "kind": a.kind, "name": name, "uid": "uid-" + ns + "-" + name, "controller": true}},
				"annotations": obj{"crossplane.io/external-name": fmt.Sprintf("%s-%05x", mr, 0x10000+n*193)}, "labels": obj{"crossplane.io/composite": name}}
			conds := []obj{cond("Synced", "True", "ReconcileSuccess", "", since), cond("Ready", "True", "Available", "", since)}
			cfg := "default"
			if f, ok := faults[p.kind]; ok {
				if f.conds != nil {
					conds = f.conds
				}
				if f.cfg != "" {
					cfg = f.cfg
				}
				for k, v := range f.meta {
					if k == "annotations" {
						for ak, av := range v.(obj) {
							m["annotations"].(obj)[ak] = av
						}
						continue
					}
					m[k] = v
				}
			}
			b.put(av, p.kind, ns, mr, age, m, obj{"providerConfigRef": obj{"kind": "ClusterProviderConfig", "name": cfg}, "forProvider": obj{"region": "eu-west-1"}}, conds...)
			refs = append(refs, obj{"apiVersion": av, "kind": p.kind, "name": mr})
		}
		rd := cond("Ready", "True", "Available", "", since)
		if !ready {
			// As Crossplane says it: which of its resources it waits for.
			var unready []string
			for _, p := range a.parts {
				if _, ok := faults[p.kind]; ok {
					unready = append(unready, p.suffix)
				}
			}
			rd = cond("Ready", "False", "Creating", "Unready resources: "+strings.Join(unready, ", "), waiting)
		}
		b.put(plat+"/v1", a.kind, ns, name, age, nil,
			obj{"crossplane": obj{"compositionRef": obj{"name": a.composition}, "compositionRevisionRef": obj{"name": fmt.Sprintf("%s-%07x", a.composition, 0x3a1f00+2*0x51d)}, "resourceRefs": refs}, "region": "eu-west-1"},
			cond("Synced", "True", "ReconcileSuccess", "", since), rd)
	}
	failing := func(h float64, msg string) fault {
		return fault{conds: []obj{cond("Synced", "False", "ReconcileError", msg, h), cond("Ready", "False", "Creating", "", h)}}
	}

	teams := []struct {
		ns    string
		words []string
		mix   map[string]int // how many of each API
	}{
		{"team-payments", []string{"ledger", "invoices", "payouts", "refunds", "cards", "risk", "settlement", "fx"}, map[string]int{"XDatabase": 9, "XBucket": 12, "XQueue": 14, "XRepository": 8}},
		{"team-search", []string{"index", "crawler", "ranking", "suggest", "catalog", "synonyms"}, map[string]int{"XDatabase": 4, "XBucket": 9, "XQueue": 6, "XCluster": 3, "XRepository": 5}},
		{"team-data", []string{"lake", "events", "exports", "reports", "features", "warehouse", "staging"}, map[string]int{"XDatabase": 5, "XBucket": 22, "XQueue": 4, "XRepository": 4}},
		{"team-web", []string{"shop", "checkout", "accounts", "assets", "sessions", "mail"}, map[string]int{"XDatabase": 6, "XBucket": 7, "XQueue": 9, "XRepository": 9}},
		{"team-ml", []string{"training", "serving", "notebooks", "datasets", "eval"}, map[string]int{"XBucket": 8, "XCluster": 5, "XRepository": 3}},
		{"team-mobile", []string{"push", "sync", "uploads", "config"}, map[string]int{"XDatabase": 2, "XBucket": 4, "XQueue": 5, "XRepository": 4}},
		{"platform", []string{"core", "edge", "shared", "observability", "backup"}, map[string]int{"XNetwork": 9, "XCluster": 4, "XBucket": 6, "XRepository": 6}},
		{"sandbox", []string{"demo", "spike", "trial"}, map[string]int{"XDatabase": 1, "XBucket": 3, "XNetwork": 2}},
	}
	denied := func(i int) string {
		return fmt.Sprintf(`create failed: cannot create Bucket: operation error S3: CreateBucket, https response error StatusCode: 403, RequestID: %016X, api error AccessDenied: User: arn:aws:sts::040334744332:assumed-role/crossplane-provider-aws-s3/%012x is not authorized to perform: s3:CreateBucket`, 0x9E3779B97F4A7C15*uint64(i+1), 0x51d3a7*(i+3))
	}
	quota := `create failed: cannot create Instance: googleapi: Error 403: Quota 'CPUS' exceeded. Limit: 240.0 in region europe-west4., quotaExceeded`
	for _, t := range teams {
		for _, a := range apis { // in a fixed order, so the demo is the same every time
			count := t.mix[a.kind]
			short := strings.ToLower(strings.TrimPrefix(a.kind, "X"))
			for i := 0; i < count; i++ {
				name := t.words[i%len(t.words)]
				if i >= len(t.words) {
					name = fmt.Sprintf("%s-%d", name, i/len(t.words)+1)
				}
				name += "-" + short
				age := 48 + r.Float64()*2400
				switch {
				case t.ns == "team-data" && a.kind == "XBucket" && i >= 18:
					// New this morning, and the role may not create them.
					h := 2.1 + r.Float64()*0.6
					f := failing(h, denied(i))
					compose(t.ns, name, a, h+0.2, h, map[string]fault{"Bucket": f})
				case t.ns == "team-ml" && a.kind == "XCluster" && i == 4:
					f := failing(9.3, quota)
					compose(t.ns, name, a, 9.6, 9.3, map[string]fault{"Instance": f})
				case t.ns == "team-web" && a.kind == "XQueue" && i >= 6:
					h := 26 + float64(i)
					f := fault{cfg: "web-prod", conds: []obj{cond("Synced", "False", "ReconcileError", `connect failed: cannot get referenced ClusterProviderConfig: ClusterProviderConfig.aws.m.upbound.io "web-prod" not found`, h), cond("Ready", "False", "Creating", "", h)}}
					compose(t.ns, name, a, h+1, h, map[string]fault{"Queue": f})
				case t.ns == "sandbox" && i == 0 && a.kind == "XBucket":
					// Made minutes ago: synced, and not ready yet.
					f := fault{conds: []obj{cond("Synced", "True", "ReconcileSuccess", "", 0.1)}}
					compose(t.ns, name, a, 0.15, 0, map[string]fault{"Bucket": f})
				case t.ns == "platform" && a.kind == "XBucket" && i == 1:
					f := fault{conds: []obj{cond("Synced", "False", "ReconcilePaused", "", 70), cond("Ready", "True", "Available", "", 400)}, meta: obj{"annotations": obj{"crossplane.io/paused": "true"}}}
					compose(t.ns, name, a, age, 0, map[string]fault{"Bucket": f})
				case t.ns == "sandbox" && a.kind == "XNetwork" && i == 1:
					f := fault{meta: obj{"deletionTimestamp": ago(0.4), "finalizers": []string{"finalizer.managedresource.crossplane.io"}}}
					compose(t.ns, name, a, age, 0, map[string]fault{"Account": f, "Container": f})
				default:
					compose(t.ns, name, a, age, 0, nil)
				}
			}
		}
	}

	event := func(ns, uid, typ, reason, msg string, count int) {
		s.events = append(s.events, obj{"metadata": obj{"name": fmt.Sprintf("ev-%d", len(s.events)), "namespace": ns},
			"involvedObject": obj{"uid": uid}, "type": typ, "reason": reason, "message": msg, "count": count,
			"firstTimestamp": ago(2.4), "lastTimestamp": ago(0.05), "source": obj{"component": "managed/bucket.s3.aws.m.upbound.io"}})
	}
	// Every object has an identity of its own, as in a cluster. Two that
	// shared one would be one object to Planespotter, and its totals would
	// stop adding up.
	seen := map[string]string{}
	for path, list := range s.lists {
		for _, o := range list {
			uid := o["metadata"].(obj)["uid"].(string)
			if other, ok := seen[uid]; ok {
				panic("demo: " + uid + " is in both " + other + " and " + path)
			}
			seen[uid] = path
		}
	}

	event("team-data", "uid-team-data-features-3-bucket-bucket", "Warning", "CannotCreateExternalResource", "cannot create Bucket: AccessDenied", 38)
}
