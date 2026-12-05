GO ?= go

.PHONY: all test model

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 连接层复盘分析：台账对账、事务时长-池耗尽扫描、事务内外远程调用对照，
# 并刷新 docs/postmortems/data/incident_ledger.csv 与 pool_model_results.json。
model:
	$(GO) run ./cmd/poolmodel
