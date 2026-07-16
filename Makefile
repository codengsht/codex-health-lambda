.PHONY: test build clean

GOOS ?= linux
GOARCH ?= arm64

test:
	go test ./...

build:
	mkdir -p build
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -tags lambda.norpc -trimpath -ldflags="-s -w" -o build/bootstrap ./cmd/aws-health-event-lambda

clean:
	rm -rf build
