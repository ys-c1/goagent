GO ?= go
PY ?= python3

.PHONY: all test campaign audit figure reproduce

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 字段级严格/宽松容错 Campaign：生成校准/评测调用日志与 summary
campaign:
	$(GO) run ./cmd/tolerancecampaign --out artifacts/tolerance

# 独立逐条核对 + 前缀最优枚举 + 网格/缩放/蒙特卡洛分析
audit:
	$(PY) analysis/audit.py

# 由 audit 结果渲染 2×2 证据图
figure:
	$(PY) analysis/make_figure.py

# 一键复现整条证据链
reproduce: campaign audit figure
