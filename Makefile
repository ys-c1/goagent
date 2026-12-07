GO ?= go

.PHONY: all test lab fmt

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

lab:
	$(GO) run ./cmd/streamlab

fmt:
	$(GO) fmt ./...
