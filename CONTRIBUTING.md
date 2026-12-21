# Contributing

Bug reports, ideas and pull requests are welcome.

## Reporting a bug or suggesting something

Open an [issue](https://github.com/kubeforge-io/planespotter/issues/new/choose). For a bug, the versions of Planespotter and Crossplane and what the page showed against what the cluster holds are what make it findable. A screenshot helps; check it for names you would rather not publish.

## Building and testing

You need Go and Node; versions are in `go.mod` and the `Dockerfile`. `helm` is needed for the chart checks and Docker for the image.

```sh
make build        # UI and binary, into bin/planespotter
make test         # read-only lint, gofmt, go vet, go test -race; builds and tests hack too
make chart-test   # helm lint and the chart's RBAC checks
make e2e          # the UI in a browser, against a fake API server
make screenshots  # the README's pictures, taken again; run it when a page they show changes
bin/planespotter local   # run against your current kubeconfig context, on 127.0.0.1:8080
```

For UI work, `cd ui && npm run dev` serves the UI with reloading; point it at a running `planespotter local` for its API.

Without a cluster of your own, [hack](hack/README.md) has a load generator that fills a throwaway API server with Crossplane-shaped objects.

## Pull requests

Fork, branch, and open a pull request against `main`. CI builds, tests, checks the chart and installs it into a kind cluster with Crossplane. For a first-time contributor a maintainer has to start that run. The image build in CI reuses compiled packages from the last build on `main`, so it is quick unless the dependencies changed.

A change has to hold to four things:

- **It only reads.** Nothing in `cmd` or `internal` may write to a cluster, and nothing may read a Secret. `make test` fails if code could; [docs/architecture.md](docs/architecture.md#read-only-by-construction) says how that is enforced.
- **Crossplane's rules live on the server.** What makes a resource healthy, what category it is in and what it relates to are decided in `internal/semantics` and `internal/api`, never in the UI.
- **Memory per resource stays small.** The index keeps a fixed record per object. A new field there is multiplied by every resource in a cluster, so say what it costs.
- **It comes with a test.** For server changes, a Go test. For UI changes, a browser test in `e2e/tests`: they run the real binary against a fake API server whose fixture (`e2e/fakeapi/fixture.go`) is one small platform with every state the UI distinguishes. If your change needs a case the fixture lacks, add it there.

The UI has no dependencies beyond React and is written to stay that way. Its conventions are in [docs/ui.md](docs/ui.md).

Planespotter is licensed under the [Apache License 2.0](LICENSE), and a contribution is made under the same licence.

Keep a pull request to one change, and write the commit message for someone reading the history: what changed and why.
