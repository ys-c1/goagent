GO ?= go

.PHONY: all test cite

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

cite:
	$(GO) run ./cmd/goagent cite
