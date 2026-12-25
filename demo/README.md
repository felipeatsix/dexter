# Demo recordings

The recordings on the documentation site and in the README are made here, with
[VHS](https://github.com/charmbracelet/vhs): each tape in `tapes/` is a script
of keystrokes, run against a throwaway cluster with placeholder data. When
dexter's screens change, record them again; nobody records by hand.

You need Docker and [minikube](https://minikube.sigs.k8s.io/). VHS, kubectl,
micro, promtool and dexter, built from this repository, run in a container.

```sh
make demo-cluster   # demo/setup.sh: start the dexter-demo cluster, or reset it
make demo           # demo/record.sh: record every tape into docs/assets/demo/
make demo-clean     # demo/teardown.sh: delete the cluster
```

`demo/record.sh 2-rollback.tape` records one tape, but `2-rollback.tape` rolls
back the run `1-edit-container.tape` applies, in the same container: record
them together.

- **Isolation.** The cluster has its own kubeconfig, `demo/.kubeconfig`; yours
  is never read or changed. In the container, dexter runs with a fresh home,
  `/home/demo`, and sees only the `dexter-demo` context.
- **Data.** `cluster.yaml` holds what the tapes change: placeholder names and
  documentation IP ranges only. `make demo-cluster` resets the cluster to it
  before each recording.
- **Output.** An MP4 per tape, for the site, and `remove-jobs.gif`, for the
  README.

## Social preview image

`social-preview.html` is the image a link to the site shows on LinkedIn, Slack
or X. `demo/social-preview.sh` renders it with headless Chrome into
`docs/assets/social-preview.png` (1200×630), which `overrides/main.html` names
in every page's Open Graph tags, and `demo/social-preview-github.png`
(1280×640, not committed) to upload in the repository's **Settings → General
→ Social preview**.
