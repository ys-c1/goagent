GO ?= go

.PHONY: all test report

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

report:
	$(GO) run ./cmd/evalaudit > artifacts/evalaudit.md
	echo "wrote artifacts/evalaudit.md"
