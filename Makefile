GO ?= go

.PHONY: all test vet secbench bench

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

vet:
	$(GO) vet ./...

# 两版权限裁剪对照：生成 artifacts/security-report.md / metrics.json / cases.csv / audit.jsonl
secbench:
	$(GO) run ./cmd/secbench --rounds 50

# 耗时/内存基准：Legacy vs Secure 全语料轮次 + 字段投影
bench:
	$(GO) test -bench=. -benchmem ./internal/eval/...

# 重新生成报告后打开/查看
report: secbench
	@echo "see artifacts/security-report.md"
