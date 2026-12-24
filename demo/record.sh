#!/bin/sh
# Records the tapes in demo/tapes/, in order, into docs/assets/demo/. They run
# in one container, so a later tape can roll back what an earlier one applied.
# Run demo/setup.sh first; pass tape names to record only those.
set -eu
cd "$(dirname "$0")/.."
[ -f demo/.kubeconfig.internal ] || { echo "run demo/setup.sh first" >&2; exit 1; }
VERSION=$(git describe --tags --abbrev=0 2>/dev/null || echo dev)
docker build -q -f demo/Dockerfile --build-arg VERSION="$VERSION" -t dexter-demo-recorder . >/dev/null
mkdir -p docs/assets/demo
tapes=${*:-$(cd demo/tapes && ls ./*.tape)}
docker run --rm --network dexter-demo \
  -v "$PWD/demo/.kubeconfig.internal:/home/demo/.kube/config:ro" \
  -v "$PWD/demo/tapes:/vhs/tapes:ro" \
  -v "$PWD/docs/assets/demo:/vhs/out" \
  --entrypoint sh dexter-demo-recorder -c \
  'for t in "$@"; do echo "recording $t"; vhs "tapes/$t" || exit 1; done' sh $tapes
