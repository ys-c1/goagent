#!/usr/bin/env bash
# 生成阶段多趟断点续跑：每趟 runner 内部对单 job 重试；趟间按 ok key 去重补齐失败项。
set -u
cd "$(dirname "$0")/.."
for p in 1 2 3 4; do
  echo "=== GENERATION PASS $p start $(date '+%H:%M:%S') ==="
  ./study/bin/runner --out study/data/raw_answers.jsonl --resume \
    --workers 8 --max-attempts 4 --http-timeout 300 --max-tokens 8192 \
    2>&1 | tee -a study/data/runner_stream.log
  n=$(python3 -I -c "
import json
ok=set()
for l in open('study/data/raw_answers.jsonl',encoding='utf-8'):
    try: r=json.loads(l)
    except Exception: continue
    if r.get('ok'): ok.add(r['key'])
print(len(ok))")
  echo "=== PASS $p end $(date '+%H:%M:%S') ok_keys=$n / 270 ==="
  if [ "$n" -ge 270 ]; then echo "ALL 270 OK"; break; fi
  sleep 5
done
