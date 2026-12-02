GO ?= go
PY ?= python3

.PHONY: all test freshlab charts audit analysis clean

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 工具结果时效（TTL）实验：确定性仿真，产出 artifacts/ttl-data 下全部 JSON/CSV/表
freshlab:
	$(GO) run ./cmd/freshlab -out artifacts/ttl-data

# 依据 ttl-data 画四张图到 artifacts/ttl-charts（需要 matplotlib）
charts:
	$(PY) scripts/plot_ttl_curves.py --data artifacts/ttl-data --out artifacts/ttl-charts

# 独立抽查调用日志并重算不变量、逐级对账
audit:
	$(PY) -I scripts/audit_call_logs.py --data artifacts/ttl-data

# 一键复现：测试 -> 仿真 -> 日志审计 -> 画图
analysis: test freshlab audit charts
