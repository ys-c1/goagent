GO ?= go

.PHONY: all test analysis

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 时间索引实验一键复现：测试 + 确定性仿真 + 独立 Python 审计。
TIMEDATA ?= artifacts/timedata

analysis: test
	$(GO) run ./cmd/timelab -out $(TIMEDATA) | tee $(TIMEDATA)/run-output.txt
	python3 -I scripts/reconcile_timedata.py $(TIMEDATA) | tee $(TIMEDATA)/audit.txt
	python3 -I scripts/audit_timedata.py $(TIMEDATA) | tee -a $(TIMEDATA)/audit.txt
