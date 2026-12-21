# planespotter

A read-only web UI for Crossplane. What it is and how to install it is in the [repository's README](https://github.com/kubeforge-io/planespotter#readme); this page lists the values.

```sh
helm install planespotter oci://ghcr.io/kubeforge-io/charts/planespotter -n planespotter --create-namespace
```

Crossplane must be installed first. A value the chart does not know is rejected by its schema.

## What it creates

| Object | When |
| --- | --- |
| Deployment, Service, ServiceAccount | Always |
| ClusterRole and ClusterRoleBinding: `get`, `list`, `watch` on CRDs, Events, the Deployment called `crossplane` and `rbac.extraRules` | `rbac.create` |
| ClusterRoleBinding to Crossplane's `crossplane-view` | `rbac.crossplaneViewRole` is set |
| Role and RoleBinding for one Lease, whatever `rbac.create` says | `replicaCount` is 2 or more |
| PodDisruptionBudget | `replicaCount` is 2 or more |
| HTTPRoute | `httpRoute.enabled` |
| Ingress | `ingress.enabled` |
| NetworkPolicy | `networkPolicy.enabled` |

## Values

### Workload

| Value | Default | |
| --- | --- | --- |
| `replicaCount` | `1` | Two or more share one set of watches through a Lease: availability, not capacity |
| `revisionHistoryLimit` | `3` | Old ReplicaSets kept |
| `image.repository` | `ghcr.io/kubeforge-io/planespotter` | |
| `image.tag` | chart's `appVersion` | |
| `image.digest` | `""` | `sha256:...`, to pin the image |
| `image.pullPolicy` | `IfNotPresent` | |
| `imagePullSecrets` | `[]` | |
| `clusterName` | `""` | Name shown in the UI |
| `qps` | `50` | Requests per second to the API server, at most |
| `extraEnv` | `[]` | Further environment variables, such as `HTTPS_PROXY` |
| `resources` | 100m, 256Mi; limit 512Mi | Allow 150Mi plus 2Ki per resource. The Go runtime is held a tenth under the memory limit |

### Access to the cluster

| Value | Default | |
| --- | --- | --- |
| `rbac.create` | `true` | Create the cluster-wide read access. With `false` you grant it yourself; the Lease Role for replicas is still created |
| `rbac.crossplaneViewRole` | `crossplane-view` | ClusterRole with read access to Crossplane's kinds. Bound as named, so it must only read; `cluster-admin`, `admin`, `edit` and Crossplane's admin and edit roles are refused. `""` if you run Crossplane without its RBAC manager |
| `rbac.events` | `true` | Read Events, for the Events tab |
| `rbac.crossplaneDeployment` | `true` | Read the Deployment called `crossplane`, and no other, for the Crossplane version on the overview |
| `rbac.extraRules` | `[]` | `apiGroups` and `resources` to read besides. Verbs are fixed; Secrets, wildcards and subresources such as `pods/exec` are refused |
| `serviceAccount.create` | `true` | |
| `serviceAccount.name` | `""` | |
| `serviceAccount.annotations` | `{}` | |

### Access to the UI

Planespotter has no authentication of its own. Whatever routes to it must authenticate for it.

| Value | Default | |
| --- | --- | --- |
| `service.type` | `ClusterIP` | |
| `service.port` | `80` | |
| `service.annotations` | `{}` | |
| `httpRoute.enabled` | `false` | Gateway API `HTTPRoute`, `gateway.networking.k8s.io/v1` |
| `httpRoute.parentRefs` | `[]` | The Gateway to attach to. Required when enabled |
| `httpRoute.hostnames` | `[]` | |
| `httpRoute.filters` | `[]` | Filters for the one rule, such as an `ExtensionRef` to your gateway's authentication |
| `httpRoute.timeouts` | `{}` | `request: 0s` keeps the live-update stream from being cut |
| `httpRoute.annotations`, `httpRoute.labels` | `{}` | |
| `ingress.enabled` | `false` | Classic Ingress |
| `ingress.className` | `""` | |
| `ingress.host` | `""` | Required when enabled |
| `ingress.tls` | `[]` | |
| `ingress.annotations`, `ingress.labels` | `{}` | |
| `networkPolicy.enabled` | `false` | Inbound only. The replicas may always reach each other; `kubectl port-forward` and probes are not affected |
| `networkPolicy.ingressFrom` | `[]` | NetworkPolicy peers that may connect, such as your gateway's namespace |

### Scheduling and metadata

| Value | Default | |
| --- | --- | --- |
| `podDisruptionBudget.enabled` | `true` | Rendered with two or more replicas |
| `podDisruptionBudget.minAvailable` | `1` | |
| `affinity` | `{}` | With two or more replicas and no `topologySpreadConstraints`, replicas prefer different nodes |
| `topologySpreadConstraints` | `[]` | |
| `nodeSelector`, `tolerations`, `priorityClassName` | empty | |
| `podSecurityContext`, `securityContext` | restricted | Non-root, read-only root filesystem, no capabilities, `RuntimeDefault` seccomp. On OpenShift unset `runAsUser` and `runAsGroup` |
| `commonLabels` | `{}` | On everything the chart creates |
| `podLabels`, `podAnnotations`, `deploymentAnnotations` | `{}` | |
| `nameOverride`, `fullnameOverride` | `""` | |
