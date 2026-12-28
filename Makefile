BINARY  := deye-go-exporter
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test e2e vet lint security tidy snapshot clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) .

test:
	go test -race ./...

# Builds the image and runs it with Prometheus, Grafana and a fake logger.
e2e:
	go test -tags e2e -count=1 -v ./e2e

vet:
	go vet ./...

lint:
	golangci-lint run

security:
	scripts/security-scan.sh

tidy:
	go mod tidy

snapshot:
	goreleaser release --snapshot --clean

clean:
	rm -rf $(BINARY) dist
