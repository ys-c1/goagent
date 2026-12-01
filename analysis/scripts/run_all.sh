#!/usr/bin/env bash
# 全流程复现：生成数据 -> 分析 -> 出图。输出固定到 analysis/data 与 analysis/out。
set -euo pipefail
cd "$(dirname "$0")/.."
python3 scripts/gen_data.py   --outdir data
python3 scripts/analyze.py    --datadir data --outdir out
python3 scripts/make_plots.py --indir out  --outdir out
echo "OK: 见 out/ 下 4 张 PNG、编号 CSV 与 summary.json"
