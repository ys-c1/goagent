GO ?= go
PY ?= python3

.PHONY: all test timeexp oracle

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 时间范围解析→过滤端到端验证（生成 artifacts/results/ 证据）
timeexp:
	$(GO) run ./cmd/timeexp

# 独立 Python 预言机三方对账
oracle:
	$(PY) -I artifacts/timebench/oracle_check.py
