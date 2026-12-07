#!/usr/bin/env bash
# The promises the chart's RBAC makes, checked on what it renders.
set -euo pipefail
cd "$(dirname "$0")/.."
chart=charts/planespotter
read_only='^\s*verbs: \["get", "list", "watch"\]$'

# A default install grants read verbs only, and makes no Role at all.
out=$(helm template ps $chart -n planespotter)
grep -q 'verbs:' <<<"$out" || { echo "chart: rendered no rules" >&2; exit 1; }
if grep 'verbs:' <<<"$out" | grep -vE "$read_only"; then
  echo "chart: a default install must grant get, list and watch only" >&2; exit 1
fi
if grep -q '^kind: Role$' <<<"$out"; then echo "chart: one replica must not get a Role" >&2; exit 1; fi

# Several replicas add exactly one thing: the Lease, by name.
out=$(helm template ps $chart -n planespotter --set replicaCount=2)
extra=$(grep 'verbs:' <<<"$out" | grep -vE "$read_only" | sort | tr -d ' \n')
[ "$extra" = 'verbs:["create"]verbs:["get","update"]' ] || { echo "chart: unexpected write verbs: $extra" >&2; exit 1; }
grep -q 'resources: \["leases"\]' <<<"$out"

# Secrets and wildcards cannot be granted, and verbs cannot be set.
for rule in '{"apiGroups":[""],"resources":["secrets"]}' '{"apiGroups":[""],"resources":["*"]}' '{"apiGroups":[""],"resources":["configmaps"],"verbs":["delete"]}'; do
  if helm template ps $chart --set-json "rbac.extraRules=[$rule]" >/dev/null 2>&1; then
    echo "chart: accepted the rule $rule" >&2; exit 1
  fi
done
# A legitimate extra rule renders, read-only.
out=$(helm template ps $chart --set-json 'rbac.extraRules=[{"apiGroups":[""],"resources":["configmaps"]}]')
grep -q '"configmaps"' <<<"$out"
if grep 'verbs:' <<<"$out" | grep -vE "$read_only"; then exit 1; fi
echo "chart: ok"
