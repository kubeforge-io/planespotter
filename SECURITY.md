# Security

## Reporting a vulnerability

Report it privately through GitHub: on the repository's [Security tab](https://github.com/kubeforge-io/planespotter/security/advisories/new), choose "Report a vulnerability". Please do not open a public issue for it.

You will get an answer within five working days. A confirmed vulnerability is fixed in a new release, and the advisory is published with it and credits you unless you would rather not be named.

## Supported versions

Only the latest release gets fixes. Planespotter is at 0.x and keeps no state, so upgrading is replacing the pod.

## What counts

Planespotter makes a few promises about what it does in a cluster; they are listed in the [README](README.md#what-it-may-do-in-your-cluster). Anything that breaks one is a vulnerability:

- a way to make it create, change or delete anything in a cluster, other than its own Lease;
- a way to make it read a Secret, or show the content of one;
- a way for a web page to reach a `planespotter local` instance from the same browser;
- script injection in the UI through what a cluster holds, such as a name, a label or a condition message;
- a chart value that grants more than `get`, `list` and `watch`.

## What does not

**There is no authentication, by design.** Anyone who can reach the service can read everything Planespotter can read: every Crossplane resource, its conditions, its events and its YAML, which includes `spec.forProvider`. Reaching it without logging in is therefore not a vulnerability; exposing it without a proxy that authenticates is a deployment mistake the README and the chart warn about.

Requests are not rate limited either. Someone who can reach the service can make it work hard.

## How releases are built

- Images and charts are built by the [release workflow](.github/workflows/release.yaml) from a tag on `main`, and installed from the registry into a kind cluster before the release is created.
- Images carry an SBOM and build provenance. They are not signed yet.
- Dependencies are updated weekly by Dependabot, at least three days after a release is published. The update is merged automatically when the whole of CI passes, the install into a cluster included; a major version waits for a person.
