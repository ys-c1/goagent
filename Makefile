GO ?= go

.PHONY: all test bench analyze

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 压测：strict/naive × 并行度 1..4，各重复 20 次，结果写 artifacts/bench.json
bench:
	$(GO) run ./cmd/bench > artifacts/bench.json

# 分析：读写标注、必须串行工具对集合、并行度上界，写 artifacts/analysis.json
analyze:
	$(GO) run ./cmd/analyze > artifacts/analysis.json
