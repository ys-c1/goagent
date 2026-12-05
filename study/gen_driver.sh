#!/usr/bin/env bash
# 全量生成驱动：多趟断点续跑到 320 ok；每趟后镜像数据到 artifacts（跨会话重置可存活）。
set -u
cd "$(dirname "$0")/.."
TOTAL=320
MIRROR=artifacts/study_mirror
mkdir -p study/data study/out "$MIRROR"
count_ok() {
  python3 -I -c "
import json,sys
ok=set(); tot=0
p='study/data/raw_answers.jsonl'
try:
  for l in open(p,encoding='utf-8'):
    l=l.strip()
    if not l: continue
    try: r=json.loads(l)
    except Exception: continue
    tot+=1
    if r.get('ok'): ok.add(r.get('key'))
except FileNotFoundError: pass
print(len(ok), tot)
"
}
mirror() { cp -f study/data/raw_answers.jsonl "$MIRROR/raw_answers.jsonl" 2>/dev/null || true; }
# 每 45s 镜像一次（后台），driver 退出时杀掉
( while true; do sleep 45; mirror; done ) & MIRROR_PID=$!
trap 'kill $MIRROR_PID 2>/dev/null; mirror' EXIT
for p in $(seq 1 6); do
  read nok ntot < <(count_ok)
  echo "=== DRIVER pass $p start $(date '+%F %T') ok=$nok/$TOTAL records=$ntot ==="
  if [ "$nok" -ge "$TOTAL" ]; then echo "already complete"; break; fi
  ./study/bin/runner --out study/data/raw_answers.jsonl --resume \
    --workers 8 --max-attempts 4 --http-timeout 300 --max-tokens 8192 \
    >> study/data/runner_stream.log 2>&1
  rc=$?
  mirror
  read nok ntot < <(count_ok)
  echo "=== DRIVER pass $p end $(date '+%F %T') runner_rc=$rc ok=$nok/$TOTAL records=$ntot ==="
  cp -f study/data/runner_stream.log "$MIRROR/runner_stream.log" 2>/dev/null || true
  if [ "$nok" -ge "$TOTAL" ]; then echo "ALL $TOTAL OK"; break; fi
  sleep 10
done
mirror
read nok ntot < <(count_ok)
echo "=== DRIVER FINISH $(date '+%F %T') ok=$nok/$TOTAL records=$ntot ==="
