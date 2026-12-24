# The recording environment: VHS, kubectl, micro, promtool, and dexter built
# from this repository. demo/record.sh builds it from the repository's root.
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /dexter ./cmd/dexter

FROM ghcr.io/charmbracelet/vhs:v2.0.1
ARG TARGETARCH
ARG KUBECTL_VERSION=v1.30.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends micro curl ca-certificates \
 && curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
 && chmod +x /usr/local/bin/kubectl \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /dexter /usr/local/bin/dexter
# promtool, for dexter's Prometheus syntax check, from the Prometheus the cluster runs.
COPY --from=prom/prometheus:v3.5.0 /bin/promtool /usr/local/bin/promtool
# A clean home: recordings show /home/demo/dexter/... and default settings.
ENV HOME=/home/demo
RUN mkdir -p /home/demo/.kube
WORKDIR /vhs
