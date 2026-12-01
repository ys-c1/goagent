#!/bin/bash
# 表格序列化实验的调度脚本：造计划 -> 调模型 -> 统计复核。
set -euo pipefail

PLAN=${PLAN:-artifacts/tableser/plan.json}
RESP=${RESP:-artifacts/tableser/responses.json}
WORKERS=${WORKERS:-4}

go run ./cmd/tableser plan -out "$PLAN" "$@"
python3 -I scripts/tableser_run.py --plan "$PLAN" --out "$RESP" --workers "$WORKERS" --resume
go run ./cmd/tableser analyze -plan "$PLAN" -resp "$RESP" \
  -md artifacts/tableser/results.md -tsv artifacts/tableser/review.tsv
