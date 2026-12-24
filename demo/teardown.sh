#!/bin/sh
# Deletes the dexter-demo cluster and its kubeconfig files.
set -eu
cd "$(dirname "$0")"
KUBECONFIG="$PWD/.kubeconfig" minikube delete -p dexter-demo
rm -f .kubeconfig .kubeconfig.internal
