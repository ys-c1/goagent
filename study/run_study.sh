#!/usr/bin/env bash
# 端到端复现“机型适用范围过度概括”实验。
# 用法（仓库根目录）：bash study/run_study.sh
# 环境依赖：Go 工具链；python3（含 requests/pandas/numpy）；
#           模型网关可用（ANTHROPIC_BASE_URL / ANTHROPIC_AUTH_TOKEN / ANTHROPIC_MODEL）；
#           图表步骤需要 matplotlib（可用 `python3 -m venv /tmp/chartvenv && /tmp/chartvenv/bin/pip install matplotlib scipy`，
#           或通过 CHART_PY 指定解释器）。
# 断点续跑：runner 与 judge 都按 key 去重，中断后重跑本脚本即可。
set -euo pipefail
cd "$(dirname "$0")/.."

PY="${PY:-python3}"
CHART_PY="${CHART_PY:-/tmp/chartvenv/bin/python}"
if [ ! -x "$CHART_PY" ]; then CHART_PY="$PY"; fi

echo "[1/6] 生成受控语料：50 篇文档 / 30 机型 / 4 组结构 / 20 场景×3 位置探针"
"$PY" -I study/build_corpus.py

echo "[2/6] 构建 Go 实验器（驱动真实 goagent chunk/retrieve/prompt 链路）"
gofmt -w study/runner/main.go
go vet ./study/runner
go build -o study/bin/runner ./study/runner

echo "[3/6] 运行模型回答（320 job：50×3 主条件 + 50 自然问题轨 + 20×3×2 位置探针；SSE 流式）"
./study/bin/runner --out study/data/raw_answers.jsonl --resume \
  --workers "${WORKERS:-8}" --max-attempts 4 --http-timeout 300 --max-tokens 8192

echo "[4/6] 规则标注 + LLM 裁判（断点续跑）"
"$PY" -I study/judge.py --workers "${JUDGE_WORKERS:-6}"

echo "[5/6] 统计分析：四组条数、位置效应、干预代价、探针配对、错误台账、一致性"
"$PY" -I study/analyze.py

echo "[6/6] 生成人工复核包与图表"
"$PY" -I study/manual_pack.py || true
"$CHART_PY" -I study/charts.py || echo "（图表跳过：安装 matplotlib 后用 CHART_PY=<python> 重跑 study/charts.py）"

cat <<'TIP'

下一步（人工复核）：
  1. 阅读 study/out/manual_pack_base.md（50 篇基线全检）与 study/out/manual_pack_sample.md（36 条分层抽检）；
  2. 按裁决填写 study/out/manual_verdicts_filled.csv（列：key,manual_over,manual_claim,note）；
  3. 重跑：python3 -I study/analyze.py && /tmp/chartvenv/bin/python -I study/charts.py
  4. 最终报告：study/REPORT.md（数字由 study/out/report_tables.md / summary.json 生成）。
TIP
