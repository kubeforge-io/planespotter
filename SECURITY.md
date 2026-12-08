# Security

## Reporting a vulnerability

Please report it privately, through [Report a vulnerability](https://github.com/kubeforge-io/planespotter/security/advisories/new) on this repository, not in a public issue. Say what you found, how to reproduce it, and which version it is in. You will get an answer within a week.

Fixes go into the latest release; older releases are not patched.

## What to expect of Planespotter

- It never creates, changes or deletes anything in a cluster, and never reads Secrets. How that is enforced is in [docs/architecture.md](docs/architecture.md#read-only-by-construction).
- **It has no authentication.** Anyone who can reach its service can read the names, conditions, events and YAML of every Crossplane resource it follows. Keep it behind `kubectl port-forward`, or behind a gateway that authenticates. This is a known limit, not a vulnerability to report.
- A way to make it write to a cluster, read a Secret, or show more than its ServiceAccount may read is a vulnerability, and so is anything that lets a page run script it did not ship.
