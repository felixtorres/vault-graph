.PHONY: build test fmt vet check clean

BINARY := vault-graph

build:
	go build -o bin/$(BINARY) ./cmd/$(BINARY)

test:
	go test ./...

fmt:
	gofmt -w .

vet:
	go vet ./...

check: fmt vet test

clean:
	rm -rf bin/ .vault-graph/
