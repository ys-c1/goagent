# -*- coding: utf-8 -*-
"""采集：按 lang_common.all_cells() 逐条调用本地 Anthropic 兼容端点。

用法：python3 -I analysis/collect_lang.py [--workers 4] [--only COMBO,POLICY,QID]
断点续跑：已存在于 raw 文件的 (combo, policy, qid, repeat) 自动跳过。
输出：artifacts/align/raw.jsonl，每行一条完整请求与回答。
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import sys
import time
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lang_common import MODEL, MAX_TOKENS, all_cells, build_messages  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "artifacts" / "align" / "raw.jsonl"
BASE = os.environ.get("ANTHROPIC_BASE_URL", "http://127.0.0.1:18899").rstrip("/")
TOKEN = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
HEADERS_EXTRA = os.environ.get("ANTHROPIC_CUSTOM_HEADERS", "")
TIMEOUT_S = 180
RETRIES = 3


def extra_headers() -> dict:
    out = {}
    for line in HEADERS_EXTRA.splitlines():
        if ":" in line:
            k, v = line.split(":", 1)
            out[k.strip()] = v.strip()
    return out


def done_keys() -> set:
    keys = set()
    if OUT.exists():
        for line in OUT.read_text(encoding="utf-8").splitlines():
            if not line.strip():
                continue
            r = json.loads(line)
            keys.add((r["combo"], r["policy"], r["question_id"], r["repeat"]))
    return keys


def call_once(system: str, user: str) -> dict:
    body = {
        "model": MODEL,
        "max_tokens": MAX_TOKENS,
        "messages": [{"role": "user", "content": user}],
    }
    if system:
        body["system"] = system
    req = urllib.request.Request(
        BASE + "/v1/messages",
        data=json.dumps(body).encode("utf-8"),
        headers={
            "content-type": "application/json",
            "anthropic-version": "2023-06-01",
            "x-api-key": TOKEN,
            **extra_headers(),
        },
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=TIMEOUT_S) as resp:
        return json.loads(resp.read().decode("utf-8"))


def extract_text(payload: dict) -> str:
    parts = [b.get("text", "") for b in payload.get("content", []) if b.get("type") == "text"]
    return "\n".join(p for p in parts if p).strip()


def run_cell(cell) -> dict | None:
    combo, policy, qid, repeat = cell
    instr_lang, doc_lang = combo.replace("-doc", "").replace("-instr", "").split("/")
    target_lang = instr_lang
    system, user = build_messages(combo, policy, qid)
    rid = hashlib.sha1(f"{combo}|{policy}|{qid}|{repeat}".encode()).hexdigest()[:16]

    last_err = None
    for attempt in range(1, RETRIES + 1):
        t0 = time.time()
        try:
            payload = call_once(system, user)
            answer = extract_text(payload)
            elapsed = round(time.time() - t0, 2)
            if not answer:
                last_err = "empty text block; stop_reason=%s" % payload.get("stop_reason")
                continue
            return {
                "id": rid,
                "combo": combo,
                "instr_lang": instr_lang,
                "doc_lang": doc_lang,
                "target_lang": target_lang,
                "policy": policy,
                "question_id": qid,
                "repeat": repeat,
                "system": system,
                "user": user,
                "answer": answer,
                "usage": payload.get("usage", {}),
                "stop_reason": payload.get("stop_reason"),
                "model": payload.get("model"),
                "elapsed_s": elapsed,
                "attempts": attempt,
            }
        except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as e:
            last_err = f"{type(e).__name__}: {e}"
            time.sleep(min(2 ** attempt, 10))
    print(f"[FAIL] {cell} -> {last_err}", file=sys.stderr)
    return None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--workers", type=int, default=4)
    ap.add_argument("--only", default="", help="逗号分隔的过滤前缀，如 zh-instr/en-doc,baseline")
    args = ap.parse_args()

    OUT.parent.mkdir(parents=True, exist_ok=True)
    skip = done_keys()
    cells = all_cells()
    if args.only:
        prefixes = tuple(p.strip() for p in args.only.split(",") if p.strip())
        cells = [c for c in cells if any(str(x).startswith(prefixes) for x in c for p in prefixes)]
    todo = [c for c in cells if c not in skip]
    print(f"total={len(cells)} done={len(cells) - len(todo)} todo={len(todo)} workers={args.workers}")

    completed = 0
    with ThreadPoolExecutor(max_workers=args.workers) as pool, OUT.open("a", encoding="utf-8") as f:
        futures = {pool.submit(run_cell, c): c for c in todo}
        for fut in as_completed(futures):
            rec = fut.result()
            if rec is None:
                continue
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
            completed += 1
            if completed % 10 == 0 or completed == len(todo):
                print(f"  {completed}/{len(todo)} written")
    print("done. out =", OUT)


if __name__ == "__main__":
    main()
