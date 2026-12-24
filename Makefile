BINARY  := dexter
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test vet fmt check clean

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

clean:
	rm -rf bin
