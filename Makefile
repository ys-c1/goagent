GO ?= go

.PHONY: all test lab

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 四组裁剪方案引用悬空对照实验，产物写到 artifacts/citation-budget/
lab:
	$(GO) run ./cmd/trimlab
