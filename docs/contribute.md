# Contribute

dexter grows one careful chore at a time, and help is welcome.

<div class="grid cards" markdown>

-   :lucide-bug:{ .lg .middle } __Report a bug__

    ---

    dexter did something wrong, failed, or said something misleading? Tell us
    what you did and what happened.

    [:lucide-arrow-right: Open a bug report](https://github.com/felipeatsix/dexter/issues/new?template=bug_report.yml)

-   :lucide-lightbulb:{ .lg .middle } __Suggest a chore__

    ---

    A change you still make by hand with `kubectl`? Describe it, and what dexter
    should check before and after.

    [:lucide-arrow-right: Suggest a feature](https://github.com/felipeatsix/dexter/issues/new?template=feature_request.yml)

-   :lucide-git-pull-request:{ .lg .middle } __Send a fix or a feature__

    ---

    Small fixes go straight to a pull request; new features start with an
    issue. Issues labeled `good first issue` are a good start.

    [:lucide-arrow-right: Read the contributing guide](https://github.com/felipeatsix/dexter/blob/main/CONTRIBUTING.md)

-   :lucide-book-open:{ .lg .middle } __Improve these pages__

    ---

    Each page has an edit button at the top. The pages are Markdown in the
    repository's `docs/` folder; `make docs` previews them.

    [:lucide-arrow-right: The docs folder](https://github.com/felipeatsix/dexter/tree/main/docs)

</div>

## Working on dexter

You only need Go: the tests use a fake `kubectl`, so no cluster is needed.

```sh
git clone https://github.com/<you>/dexter && cd dexter
make check   # gofmt, go vet and the tests: what CI runs on your pull request
```

A new feature reuses dexter's [pipeline](how-it-works.md), so most of the work
is what it changes and what it checks. The
[contributing guide](https://github.com/felipeatsix/dexter/blob/main/CONTRIBUTING.md#adding-a-feature)
explains the pieces.

Everyone taking part follows the
[code of conduct](https://github.com/felipeatsix/dexter/blob/main/CODE_OF_CONDUCT.md).
Report security problems privately, as the
[security policy](https://github.com/felipeatsix/dexter/blob/main/SECURITY.md)
says.
