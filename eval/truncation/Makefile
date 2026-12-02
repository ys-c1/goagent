# 截断评测流水线。纯标准库，必须在 python -I 隔离模式下可跑（不依赖 cwd / user site）。
PY ?= python3
MODE ?= neutral

.PHONY: help fixture test run regrade judge manual audit analyze report all go-test clean
help:
	@echo "make fixture  导出 Go 跨语言夹具"
	@echo "make test     Python 单测"
	@echo "make go-test  Go 单测（含跨语言一致性）"
	@echo "make run      主实验 MODE=neutral|guarded"
	@echo "make regrade  不重调模型，用最新判分器重算 graded"
	@echo "make judge    独立 LLM 复核"
	@echo "make manual   生成人工复核工作簿（需人工填写 human_verdict）"
	@echo "make audit    独立确定性审计，回填 manual_review.csv"
	@echo "make analyze  统计聚合"
	@echo "make report   生成 Markdown 报告"
	@echo "make all      run+judge+analyze+report（manual/audit 单独跑）"

fixture:
	$(PY) -I export_go_fixture.py

test:
	$(PY) -I -m pytest -q

go-test:
	cd ../.. && go test ./...

run:
	$(PY) -I runner.py --prompt-mode $(MODE)

regrade:
	$(PY) -I regrade.py --prompt-mode $(MODE)

judge:
	$(PY) -I judge_review.py --prompt-mode $(MODE) --workers 6

manual:
	$(PY) -I manual_review.py --prompt-mode $(MODE)

audit:
	$(PY) -I audit_independent.py --prompt-mode $(MODE)

analyze:
	$(PY) -I analyze.py --prompt-mode $(MODE)

report:
	$(PY) -I report.py --prompt-mode $(MODE)

all: run judge analyze report

clean:
	rm -f ../../artifacts/eval/*.jsonl ../../artifacts/eval/*.json ../../artifacts/eval/*.csv ../../artifacts/eval/*.md
