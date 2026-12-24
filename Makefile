BINARY  := dexter
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test vet clean

build: ## Build ./bin/dexter
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/dexter

install: ## Install dexter into $(go env GOBIN) or $(go env GOPATH)/bin
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/dexter

test:
	go test ./...

vet:
	go vet ./...

clean:
	rm -rf bin
