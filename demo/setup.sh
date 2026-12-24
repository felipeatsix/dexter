#!/bin/sh
# Starts the throwaway dexter-demo cluster that the recordings run against
# (minikube, on Docker), and resets it to demo/cluster.yaml. It writes its own
# kubeconfig files, demo/.kubeconfig and demo/.kubeconfig.internal, and never
# touches yours. demo/teardown.sh deletes the cluster.
set -eu
cd "$(dirname "$0")"
PROFILE=dexter-demo
export KUBECONFIG="$PWD/.kubeconfig"

if ! minikube -p "$PROFILE" status >/dev/null 2>&1; then
  # A short kubelet sync, so Prometheus sees a changed ConfigMap in seconds.
  minikube start -p "$PROFILE" --driver=docker --kubernetes-version=v1.30.0 \
    --cpus=2 --memory=4g --extra-config=kubelet.sync-frequency=5s
fi
minikube -p "$PROFILE" update-context >/dev/null

# The image the recordings switch to, pulled ahead so the rollout takes seconds.
minikube -p "$PROFILE" image pull nginx:1.28-alpine
# apply creates what is missing; replace then resets every object to exactly
# cluster.yaml, dropping what an earlier recording added (apply alone keeps
# fields it never managed, such as a variable the recording added).
kubectl apply -f cluster.yaml
kubectl replace -f cluster.yaml
kubectl -n shop rollout status deployment/api --timeout=5m
kubectl -n monitoring rollout status deployment/prometheus --timeout=5m

# The recording container reaches the API server on the cluster's own network.
kubectl config view --raw --minify --flatten |
  sed "s#server: https://.*#server: https://$(minikube -p "$PROFILE" ip):8443#" >.kubeconfig.internal
echo "dexter-demo is ready: run demo/record.sh"
