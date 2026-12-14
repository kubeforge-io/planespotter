#!/usr/bin/env bash
# Checks a Planespotter installed as release "planespotter" in namespace
# "planespotter": it syncs, follows Crossplane's kinds, refuses anything but
# GET, and its ServiceAccount can neither read Secrets nor change anything.
set -euo pipefail
ns=${NAMESPACE:-planespotter}
url=http://127.0.0.1:18080

kubectl -n "$ns" port-forward svc/planespotter 18080:80 >/dev/null &
trap 'kill %1 2>/dev/null || true' EXIT

for _ in $(seq 90); do
  if curl -fsS "$url/api/v1/status" 2>/dev/null | grep -q '"state":"ready"'; then ready=1; break; fi
  sleep 2
done
[ "${ready:-}" = 1 ] || { echo "smoke: never became ready" >&2; curl -sS "$url/api/v1/status" >&2 || true; exit 1; }

fail() { echo "smoke: $*" >&2; exit 1; }
kinds=$(curl -fsS "$url/api/v1/kinds")
grep -q '"kind":"Provider"' <<<"$kinds" || fail "Crossplane's Provider kind is not followed"
grep -q '"state":"forbidden"' <<<"$kinds" && fail "a kind is forbidden"
versions=$(curl -fsS "$url/api/v1/versions")
grep -qE '"kubernetes":\{"version":"v[0-9]' <<<"$versions" || fail "the Kubernetes version is not known: $versions"
grep -qE '"crossplane":\{"version":"v[0-9]' <<<"$versions" || fail "the Crossplane version is not known: $versions"
curl -fsS "$url/" | grep -qi '<!doctype html' || fail "the UI is not served"
[ "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$url/api/v1/objects")" = 405 ] || fail "POST was not refused"
sa=system:serviceaccount:$ns:planespotter
[ "$(kubectl auth can-i get secrets -A --as "$sa" || true)" = no ] || fail "the ServiceAccount can read Secrets"
[ "$(kubectl auth can-i get deployments -A --as "$sa" || true)" = no ] || fail "the ServiceAccount can read every Deployment"
[ "$(kubectl auth can-i delete providers.pkg.crossplane.io --as "$sa" || true)" = no ] || fail "the ServiceAccount can delete"
echo "smoke: ok ($(curl -fsS "$url/api/v1/status"))"
