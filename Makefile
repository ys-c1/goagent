GO ?= go
PY ?= python3
EXP_DIR := artifacts/exp

.PHONY: all test exp dashboard clean-exp

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 跑意图过滤对照实验，产出 metrics.json 与各 CSV 到 artifacts/exp/。
exp:
	$(GO) run ./cmd/exp

# 基于实验产物生成自包含 HTML 仪表盘（依赖先跑 make exp）。
dashboard:
	$(PY) -I scripts/build_dashboard.py $(EXP_DIR) $(EXP_DIR)/dashboard.html

# 一键：实验 + 仪表盘。
report: exp dashboard

clean-exp:
	rm -rf $(EXP_DIR)
