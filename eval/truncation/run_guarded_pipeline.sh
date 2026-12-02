#!/usr/bin/env bash
# guarded 全链路：重判分 → 统计 → 复核 → 人工工作簿+审计 → 报告 → 跨条件对比。
# 用法：bash run_guarded_pipeline.sh
set -euo pipefail
cd "$(dirname "$0")"
echo "== regrade ==";       python3 -I regrade.py --prompt-mode guarded
echo "== analyze ==";       python3 -I analyze.py --prompt-mode guarded
echo "== judge ==";         python3 -I judge_review.py --prompt-mode guarded --workers 6
echo "== manual ==";        python3 -I manual_review.py --prompt-mode guarded
echo "== audit ==";         python3 -I audit_independent.py --prompt-mode guarded
echo "== report ==";        python3 -I report.py --prompt-mode guarded
echo "== neutral refresh =="; python3 -I analyze.py --prompt-mode neutral; python3 -I report.py --prompt-mode neutral
echo "== compare ==";       python3 -I compare_prompts.py
echo "ALL DONE"
