# The dexter container of compose.yaml: Go to build dexter, and what it runs.
FROM golang:1.27
RUN apt-get update \
 && apt-get install -y --no-install-recommends micro vim less \
 && rm -rf /var/lib/apt/lists/* \
 && git config --system --add safe.directory /src
# The cluster's version.
COPY --from=registry.k8s.io/kubectl:v1.37.4 /bin/kubectl /usr/local/bin/kubectl
# For dexter's Prometheus syntax check.
COPY --from=prom/prometheus:v3.5.0 /bin/promtool /usr/local/bin/promtool
