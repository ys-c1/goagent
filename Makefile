GO ?= go
PY ?= python3

.PHONY: all test audit review verify reproduce

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 四组数值个数（8/16/32/64）× 100 份回答的分叉审计：
# 生成 artifacts/audit/report.md、details.json 与题面示例/字段集合证据。
audit:
	$(GO) run ./cmd/audit -seed 7 -dir artifacts/audit
	$(GO) run ./cmd/numverify -seed 7 -dir artifacts/audit

# 导出人工复核抽检清单（artifacts/audit/review.json）；
# 用 -prefill/-check 在读完原文后把人工判定与机器判定对齐。
review:
	$(GO) run ./cmd/numcheck -out artifacts/audit/review.json -seed 7 -sample 5
	$(GO) run ./cmd/numcheck -in artifacts/audit/review.json -prefill
	$(GO) run ./cmd/numcheck -in artifacts/audit/review.json -check

# 独立于 Go 的逐条核对（Python 重算），全部通过才成功。
verify:
	$(PY) -I analysis/verify.py

reproduce: test audit review verify
