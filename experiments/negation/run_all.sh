#!/usr/bin/env bash
# 否定处理实验一键复现
# 用法：在仓库根目录执行  bash experiments/negation/run_all.sh
# 依赖：go（仓库模块 goagent）、python3（仅标准库）
set -euo pipefail
REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$REPO_ROOT"

echo "[1/5] 生成 100 篇文档语料 + 四组否定句式 + 120 句抽检样本（固定种子 20261203）"
python3 -I experiments/negation/build_corpus.py

echo "[2/5] 用仓库真实 internal/retrieve（未改动）对同一语料打分，产出 Go 基准"
go run ./experiments/negation/goverify \
  artifacts/negation/go_input.json artifacts/negation/go_baseline.json

echo "[3/5] 运行 Exp1 复杂度对照 / Exp2 规则修复 / 规则评测（含 Python↔Go 一致性校验）"
python3 -I experiments/negation/run_experiment.py

echo "[4/5]  join 人工标注 manual_labels.csv，计算抽检一致性与占比偏差"
python3 -I experiments/negation/analyze.py

echo "[5/5] 生成报告配图 SVG"
python3 -I experiments/negation/make_figures.py

echo
echo "完成。关键产物："
echo "  artifacts/negation/否定处理实验报告.md   主报告"
echo "  artifacts/negation/corpus.json           100 篇语料 + 金标 + 查询"
echo "  artifacts/negation/summary.json          全部量化结果"
echo "  artifacts/negation/manual_audit_summary.json  人工抽检统计"
echo "  artifacts/negation/figures/              配图"
