#!/usr/bin/env bash
# The promises the chart's RBAC makes, checked on what it renders.
set -euo pipefail
cd "$(dirname "$0")/.."
chart=charts/planespotter
read_only='^\s*verbs: \["get", "list", "watch"\]$'

# A checkout installs the release the README names. A release sets both
# versions itself, so nothing else says when these fall behind, and a chart
# taken from the repository then runs an image from long ago.
readme=$(sed -n 's/.*charts\/planespotter --version \([0-9][^ ]*\).*/\1/p' README.md | head -1)
for field in version appVersion; do
  got=$(sed -n "s/^$field: \"\{0,1\}\([^\"]*\)\"\{0,1\}$/\1/p" $chart/Chart.yaml)
  [ -n "$readme" ] && [ "$got" = "$readme" ] || { echo "chart: $field in Chart.yaml is '$got', the README installs '$readme'" >&2; exit 1; }
done
# The release workflow says which version it is making, and that is the one
# both must name. A pre-release or a snapshot, whose version has a suffix,
# is not what the README installs.
if [[ "${RELEASE_VERSION:-}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && [ "$RELEASE_VERSION" != "$readme" ]; then
  echo "chart: releasing $RELEASE_VERSION, but the README and Chart.yaml install '$readme'" >&2; exit 1
fi

# A default install grants read verbs only, and makes no Role at all.
out=$(helm template ps $chart -n planespotter)
grep -q 'verbs:' <<<"$out" || { echo "chart: rendered no rules" >&2; exit 1; }
if grep 'verbs:' <<<"$out" | grep -vE "$read_only"; then
  echo "chart: a default install must grant get, list and watch only" >&2; exit 1
fi
if grep -q '^kind: Role$' <<<"$out"; then echo "chart: one replica must not get a Role" >&2; exit 1; fi

# Of Deployments, only Crossplane's own can be read, and only if wanted.
grep -A1 'resources: \["deployments"\]' <<<"$out" | grep -q 'resourceNames: \["crossplane"\]' || { echo "chart: Deployments are not restricted to crossplane" >&2; exit 1; }
if helm template ps $chart --set rbac.crossplaneDeployment=false | grep -q '"deployments"'; then
  echo "chart: rbac.crossplaneDeployment=false still grants Deployments" >&2; exit 1
fi

# Several replicas add exactly one thing: the Lease, by name.
out=$(helm template ps $chart -n planespotter --set replicaCount=2)
extra=$(grep 'verbs:' <<<"$out" | grep -vE "$read_only" | sort | tr -d ' \n')
[ "$extra" = 'verbs:["create"]verbs:["get","update"]' ] || { echo "chart: unexpected write verbs: $extra" >&2; exit 1; }
grep -q 'resources: \["leases"\]' <<<"$out"

# Secrets, wildcards and subresources cannot be granted, and verbs cannot be set.
for rule in '{"apiGroups":[""],"resources":["secrets"]}' '{"apiGroups":[""],"resources":["*"]}' '{"apiGroups":[""],"resources":["*/*"]}' \
  '{"apiGroups":[""],"resources":["pods/exec"]}' '{"apiGroups":["*"],"resources":["pods"]}' '{"apiGroups":[""],"resources":["configmaps"],"verbs":["delete"]}'; do
  if helm template ps $chart --set-json "rbac.extraRules=[$rule]" >/dev/null 2>&1; then
    echo "chart: accepted the rule $rule" >&2; exit 1
  fi
done
# A legitimate extra rule renders, read-only.
out=$(helm template ps $chart --set-json 'rbac.extraRules=[{"apiGroups":[""],"resources":["configmaps"]}]')
grep -q '"configmaps"' <<<"$out"
if grep 'verbs:' <<<"$out" | grep -vE "$read_only"; then exit 1; fi

# Exposure is off by default, and an HTTPRoute must name its Gateway.
out=$(helm template ps $chart)
if grep -qE '^kind: (HTTPRoute|Ingress|NetworkPolicy)$' <<<"$out"; then echo "chart: exposed by default" >&2; exit 1; fi
if helm template ps $chart --set httpRoute.enabled=true >/dev/null 2>&1; then
  echo "chart: rendered an HTTPRoute without parentRefs" >&2; exit 1
fi
out=$(helm template ps $chart --set replicaCount=2 --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gw' \
  --set 'httpRoute.hostnames[0]=ps.example.com' --set networkPolicy.enabled=true --set ingress.enabled=true --set ingress.host=ps.example.com)
for kind in HTTPRoute Ingress NetworkPolicy PodDisruptionBudget; do
  grep -q "^kind: $kind\$" <<<"$out" || { echo "chart: no $kind rendered" >&2; exit 1; }
done

# A value the chart does not know is a mistake, not something to ignore.
if helm template ps $chart --set replicas=2 >/dev/null 2>&1; then echo "chart: accepted an unknown value" >&2; exit 1; fi
# The view role is bound as named, so the names known to grant more are refused.
for role in cluster-admin admin edit crossplane-admin crossplane-edit; do
  if helm template ps $chart --set rbac.crossplaneViewRole=$role >/dev/null 2>&1; then
    echo "chart: bound the ServiceAccount to $role" >&2; exit 1
  fi
done
helm template ps $chart --set rbac.crossplaneViewRole=my-crossplane-view | grep -q 'name: my-crossplane-view'

# A cluster name is one argument, whatever is in it.
out=$(helm template ps $chart --set 'clusterName=prod: west')
grep -q -- '- "--cluster-name=prod: west"' <<<"$out" || { echo "chart: the cluster name is not one quoted argument" >&2; exit 1; }

# Replicas need their Lease even when the rest of the RBAC is someone else's.
out=$(helm template ps $chart --set rbac.create=false --set replicaCount=2)
grep -q '^kind: Role$' <<<"$out" && grep -q '^kind: RoleBinding$' <<<"$out" || { echo "chart: two replicas without a Lease Role" >&2; exit 1; }
if grep -q '^kind: ClusterRole' <<<"$out"; then echo "chart: rbac.create=false still made cluster RBAC" >&2; exit 1; fi
out=$(helm template ps $chart --set rbac.create=false)
if grep -qE '^kind: (Cluster)?Role' <<<"$out"; then echo "chart: rbac.create=false with one replica made RBAC" >&2; exit 1; fi

echo "chart: ok"
