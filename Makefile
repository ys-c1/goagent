GO ?= go
PY ?= python3

.PHONY: all test data eval analysis experiment

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 无实词查询兜底实验：重建数据 -> 跑真实检索评测 -> 统计/图表/报告表
data:
	$(PY) experiments/build_dataset.py

eval:
	$(GO) run ./cmd/evalrecall

analysis:
	$(PY) artifacts/analysis.py

experiment: data eval analysis
