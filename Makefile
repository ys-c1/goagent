GO ?= go

.PHONY: all test align

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

align:
	$(GO) run ./cmd/align-demo artifacts/align
