<!--
Thanks for contributing! CONTRIBUTING.md explains the workflow.
The title must follow Conventional Commits, for example
"fix(resume): refuse a run whose ConfigMap changed since it started":
it becomes the commit message on main.
-->

## What and why

<!-- What does this change, and why? Name the issue it closes: "Closes #123". -->

## How it was tested

<!--
New or updated tests, and what you tried by hand in the sandbox: what you did,
and what dexter said. If the change cannot affect dexter (only docs, tests or
CI, for example), say so here instead.
-->

## Checklist

- [ ] `make check` passes (gofmt, go vet, go test)
- [ ] Tests cover the change (with the fake kubectl in `internal/kube/kubetest` for code that talks to a cluster)
- [ ] **Required:** I tried this change by hand in the [sandbox](https://github.com/felipeatsix/dexter/blob/main/CONTRIBUTING.md#sandbox), or it cannot affect dexter, as explained above
- [ ] The docs in `docs/` are updated if a feature, flag or required RBAC changed, and CONTRIBUTING.md's Layout if a package was added
- [ ] No real context names, hostnames, IP addresses or other private data in the code, tests or this description
