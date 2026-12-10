VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -buildid= -X main.version=$(VERSION)

.PHONY: build test clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o bin/bulk-loagen .

test:
	gofmt -l . | (! grep .)
	go vet ./...
	go test -race ./...

clean:
	rm -rf bin
