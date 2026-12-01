GO ?= go
PYTHON ?= python3

.PHONY: all test eval

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 评测：Go 驱动真实 RAG 链路产出漏斗结果，Python 计算引用占比、
# 与人工标注逐项核对并生成 artifacts/评测报告.md。
eval:
	$(GO) run ./cmd/evalreport
	$(PYTHON) eval/analyze.py
