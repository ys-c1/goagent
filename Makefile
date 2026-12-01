GO ?= go

.PHONY: all test eval

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 跑检索评测，报告写到 build/retrieval-eval.md，明细写到 build/retrieval-eval.json
eval:
	mkdir -p build
	$(GO) run ./cmd/evalreport -md build/retrieval-eval.md -json build/retrieval-eval.json
