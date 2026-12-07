GO ?= go

.PHONY: all test alias-check

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 别名归一化核对：构建两版图谱、审计断链占比/连通分量、对比检索命中，
# 并重新生成 artifacts/alias_metrics.json 与 artifacts/alias_report.md。
alias-check:
	$(GO) run ./cmd/aliasverify
