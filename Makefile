BINARY  := dexter
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
# The docs site generator; keep in step with .github/workflows/docs.yml.
ZENSICAL := zensical@0.1.8

.PHONY: build install test vet fmt check docs docs-build demo-cluster demo demo-clean clean

build: ## Build ./bin/dexter
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/dexter

install: ## Install dexter into $(go env GOBIN) or $(go env GOPATH)/bin
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/dexter

test:
	go test ./...

vet:
	go vet ./...

fmt: ## Format every Go file with gofmt
	gofmt -w .

check: ## What CI runs on every pull request: gofmt, go vet, go test
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then \
		echo "Not gofmt-formatted (run make fmt):"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go test ./...

docs: ## Preview the docs site at http://localhost:8000/dexter/ (needs uv)
	uvx $(ZENSICAL) serve

docs-build: ## Build the docs site into ./site, as CI does (needs uv)
	uvx $(ZENSICAL) build --clean --strict

demo-cluster: ## Start or reset the throwaway cluster the demos record on (needs Docker, minikube)
	demo/setup.sh

demo: ## Record the demos in demo/tapes into docs/assets/demo (needs Docker)
	demo/record.sh

demo-clean: ## Delete the demo cluster
	demo/teardown.sh

clean:
	rm -rf bin site .cache
