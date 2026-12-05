GO ?= go
PY ?= python3

.PHONY: all test codelab audit reproduce

all: test

test:
	$(GO) vet ./...
	$(GO) test ./...

# 工具返回码 202 语义实验室：生成 1600 条调用日志、对照表与 sim_result.json（含 17 项断言）
codelab:
	$(GO) run ./cmd/codelab -out artifacts/toolcode_lab

# 独立 Python 逐条核对：从 JSONL 重算并交叉核对 sim_result/CSV，写出 audit.json 与 tables.md
audit:
	$(PY) -I analysis/audit.py

# 一键复现整条证据链（vet + 测试 + 实验室 + 独立审计，等价于 bash artifacts/toolcode_lab/run.sh）
reproduce:
	bash artifacts/toolcode_lab/run.sh
