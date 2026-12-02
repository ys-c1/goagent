#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
运行四组示例写法 × 6 查询 × N 重复 的对照实验。
调用本地 Anthropic 兼容网关（与 Claude Code 同一网关），保存原始响应与 results.jsonl。

用法：
  python3 run.py --pilot                 # 4 组 × Q1 × 1 次，冒烟
  python3 run.py --repeats 6 --workers 4 # 全量 4×6×6=144 次
  python3 run.py --variants W1,W3 --queries Q1,Q2 --repeats 2
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

import requests

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402


def gateway_config() -> tuple[str, str, str]:
    base = os.environ.get("ANTHROPIC_BASE_URL", "http://127.0.0.1:18899").rstrip("/")
    token = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
    model = os.environ.get("ANTHROPIC_MODEL", lib.MODEL)
    return base, token, model


def custom_headers() -> dict[str, str]:
    """从 ANTHROPIC_CUSTOM_HEADERS（形如 'k: v\\nk2: v2' 或逗号分隔）解析自定义头。"""
    import re
    raw = os.environ.get("ANTHROPIC_CUSTOM_HEADERS", f"x-feedback-uid: {lib.FEEDBACK_UID}")
    headers: dict[str, str] = {}
    for part in re.split(r"[\r\n,]+", raw):
        part = part.strip()
        if ":" not in part:
            continue
        k, v = part.split(":", 1)
        k, v = k.strip(), re.sub(r"[\r\n]+", " ", v).strip()
        if k and v:
            headers[k] = v
    headers.setdefault("x-feedback-uid", lib.FEEDBACK_UID)
    return headers


def call_model(messages: list[dict[str, str]], model: str, timeout: int = 240,
               temperature: float = 0.7) -> dict:
    base, token, _ = gateway_config()
    url = f"{base}/v1/messages"
    headers = {
        "content-type": "application/json",
        "anthropic-version": "2023-06-01",
        "x-api-key": token,
        "authorization": f"Bearer {token}",
        **custom_headers(),
    }
    payload = {
        "model": model,
        "max_tokens": 4096,
        "temperature": temperature,
        "messages": messages,
    }
    last_err: Exception | None = None
    for attempt in range(4):
        try:
            resp = requests.post(url, headers=headers, json=payload, timeout=(15, timeout))
            if resp.status_code in (429, 500, 502, 503, 504):
                wait = 2 ** attempt * 2
                time.sleep(wait)
                last_err = RuntimeError(f"HTTP {resp.status_code}: {resp.text[:300]}")
                continue
            resp.raise_for_status()
            return resp.json()
        except Exception as e:  # noqa: BLE001
            last_err = e
            time.sleep(2 ** attempt * 1.5)
    raise RuntimeError(f"model call failed after retries: {last_err}")


def extract_text(resp_json: dict) -> str:
    parts = []
    for block in resp_json.get("content", []):
        if block.get("type") == "text":
            parts.append(block.get("text", ""))
    return "\n".join(parts).strip()


def run_job(vid: str, qid: str, repeat: int, ds: dict, model: str,
            temperature: float = 0.7, prompt_override: list[dict] | None = None,
            run_id: str | None = None, out_jsonl: Path | None = None) -> dict:
    q = next(x for x in ds["queries"] if x["qid"] == qid)
    messages = prompt_override if prompt_override is not None else lib.build_messages(vid, q)
    rid = run_id or f"{vid}-{qid}-r{repeat}"
    t0 = time.time()
    try:
        raw = call_model(messages, model, temperature=temperature)
        answer = extract_text(raw)
        rec = {
            "run_id": rid,
            "variant": vid,
            "query_id": qid,
            "repeat": repeat,
            "model": raw.get("model", model),
            "ok": bool(answer),
            "error": None,
            "answer": answer,
            "stop_reason": raw.get("stop_reason"),
            "usage": raw.get("usage"),
            "latency_s": round(time.time() - t0, 1),
            "prompt_chars": sum(len(m["content"]) for m in messages),
            "temperature": temperature,
            "raw_file": f"out/raw/{rid}.json",
        }
        lib.RAW_DIR.mkdir(parents=True, exist_ok=True)
        (lib.RAW_DIR / f"{rid}.json").write_text(
            json.dumps(raw, ensure_ascii=False, indent=2), encoding="utf-8")
    except Exception as e:  # noqa: BLE001
        rec = {
            "run_id": rid, "variant": vid, "query_id": qid, "repeat": repeat,
            "model": model, "ok": False, "error": str(e), "answer": "",
            "stop_reason": None, "usage": None,
            "latency_s": round(time.time() - t0, 1), "prompt_chars": 0,
            "temperature": temperature, "raw_file": None,
        }
    return rec


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--variants", default=",".join(lib.VARIANT_IDS))
    ap.add_argument("--queries", default=",".join(q["qid"] for q in lib.QUERIES))
    ap.add_argument("--repeats", type=int, default=6)
    ap.add_argument("--workers", type=int, default=4)
    ap.add_argument("--temperature", type=float, default=0.7)
    ap.add_argument("--pilot", action="store_true", help="W1-W4 × Q1 × 1")
    ap.add_argument("--output", default=None, help="jsonl 输出路径（默认 out/results.jsonl 或 out/pilot.jsonl）")
    ap.add_argument("--resume", action="store_true", help="跳过输出 jsonl 中已成功的 run")
    args = ap.parse_args()

    lib.ensure_dirs()
    ds = lib.write_dataset() and lib.load_dataset()
    _, _, model = gateway_config()

    if args.pilot:
        jobs = [(v, "Q1", 0) for v in lib.VARIANT_IDS]
        out_path = Path(args.output) if args.output else (lib.OUT_DIR / "pilot.jsonl")
    else:
        vids = [v.strip() for v in args.variants.split(",") if v.strip()]
        qids = [q.strip() for q in args.queries.split(",") if q.strip()]
        jobs = [(v, q, r) for v in vids for q in qids for r in range(args.repeats)]
        out_path = Path(args.output) if args.output else (lib.OUT_DIR / "results.jsonl")
        if not out_path.is_absolute():
            out_path = Path(__file__).resolve().parent / out_path

    done_ids: set[str] = set()
    if args.resume and out_path.exists():
        for line in out_path.read_text(encoding="utf-8").splitlines():
            try:
                r = json.loads(line)
                if r.get("ok"):
                    done_ids.add(r["run_id"])
            except json.JSONDecodeError:
                pass
    jobs = [j for j in jobs if f"{j[0]}-{j[1]}-r{j[2]}" not in done_ids]
    print(f"jobs={len(jobs)} workers={args.workers} model={model} -> {out_path.name}")

    n_ok = n_fail = 0
    with out_path.open("a", encoding="utf-8") as fh, \
         ThreadPoolExecutor(max_workers=args.workers) as pool:
        futs = {pool.submit(run_job, v, q, r, ds, model, args.temperature): (v, q, r)
                for v, q, r in jobs}
        for i, fut in enumerate(as_completed(futs), 1):
            rec = fut.result()
            fh.write(json.dumps(rec, ensure_ascii=False) + "\n")
            fh.flush()
            if rec["ok"]:
                n_ok += 1
                print(f"[{i}/{len(jobs)}] {rec['run_id']} ok {rec['latency_s']}s "
                      f"ans={len(rec['answer'])} chars")
            else:
                n_fail += 1
                print(f"[{i}/{len(jobs)}] {rec['run_id']} FAIL {rec['error']}", file=sys.stderr)
    print(f"done ok={n_ok} fail={n_fail} file={out_path}")
    return 0 if n_fail == 0 else 2


if __name__ == "__main__":
    raise SystemExit(main())
