#!/usr/bin/env bash
# Fails if product code could write to the cluster: any HTTP method but GET,
# a client-go clientset (which has write verbs), or outbound HTTP that does
# not go through the read-only client. Tests are exempt.
# The read-only client in internal/kube is the only way to reach the API
# server, and it has no method that sends anything but GET.
#
# internal/ha is the one exception: it holds the Lease that replicas use to
# agree on a leader, and forwards requests between them. See ADR-0013.
set -euo pipefail
cd "$(dirname "$0")/.."

pattern='http\.Method(Post|Put|Patch|Delete)|"(POST|PUT|PATCH|DELETE)"|http\.(Post|PostForm)\(|k8s\.io/client-go/(kubernetes|dynamic)'
if hits=$(grep -rnE "$pattern" --include='*.go' --exclude='*_test.go' cmd internal | grep -v '^internal/ha/'); then
  echo "read-only lint: product code must not write to the cluster:" >&2
  echo "$hits" >&2
  exit 1
fi
# The API server is reached through internal/kube only.
if hits=$(grep -rnE 'http\.(NewRequest|NewRequestWithContext|Get|Head)\(|http\.(Client|DefaultClient|DefaultTransport)\b' --include='*.go' --exclude='*_test.go' cmd internal | grep -vE '^internal/(kube|ha)/'); then
  echo "read-only lint: outbound HTTP outside internal/kube:" >&2
  echo "$hits" >&2
  exit 1
fi
echo "read-only lint: ok"
