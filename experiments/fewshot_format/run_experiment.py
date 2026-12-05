# -*- coding: utf-8 -*-
"""跑四组 few-shot 实验：n in {1,2,4,6}，每组同批 100 条，单次调用。

- 走 ANTHROPIC_BASE_URL 兼容网关，温度固定 0.3，max_tokens 512。
- 原始响应逐条落 JSONL，支持断点续跑。
- 只对网络/5xx 重试，业务内容不重试，避免人为抬高一格率。
"""

import concurrent.futures as cf
import json
import os
import sys
import time
import urllib.error
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from materials import build_questions
from prompt_budget import build_prompt, estimate_tokens

BASE = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
TOKEN = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = os.environ.get("ANTHROPIC_MODEL", "auto_model/urm")
GROUPS = [1, 2, 4, 6]
TEMPERATURE = 0.3
MAX_TOKENS = 512
WORKERS = 8
OUT_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "raw")


def call_once(prompt: str) -> dict:
    body = json.dumps({
        "model": MODEL,
        "max_tokens": MAX_TOKENS,
        "temperature": TEMPERATURE,
        "messages": [{"role": "user", "content": prompt}],
    }).encode("utf-8")
    req = urllib.request.Request(
        BASE + "/v1/messages",
        data=body,
        headers={
            "Authorization": "Bearer " + TOKEN,
            "x-api-key": TOKEN,
            "anthropic-version": "2023-06-01",
            "content-type": "application/json",
        },
        method="POST",
    )
    last_err = None
    for attempt in range(3):
        try:
            with urllib.request.urlopen(req, timeout=180) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError) as e:
            last_err = repr(e)
            if isinstance(e, urllib.error.HTTPError) and e.code < 500:
                return {"_error": last_err, "_status": e.code}
            time.sleep(1.5 * (attempt + 1))
    return {"_error": last_err}


def extract_text(resp: dict) -> str:
    if "_error" in resp:
        return ""
    return "".join(b.get("text", "") for b in resp.get("content", []) if b.get("type") == "text")


def output_path(n: int) -> str:
    return os.path.join(OUT_DIR, "n%d.jsonl" % n)


def done_qids(path: str) -> set:
    if not os.path.exists(path):
        return set()
    out = set()
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                out.add(json.loads(line)["qid"])
    return out


def run_group(n: int, questions: list) -> None:
    os.makedirs(OUT_DIR, exist_ok=True)
    path = output_path(n)
    done = done_qids(path)
    todo = [q for q in questions if q["qid"] not in done]
    print("group n=%d: total=%d done=%d todo=%d" % (n, len(questions), len(done), len(todo)), flush=True)
    if not todo:
        return

    def job(q):
        prompt = build_prompt(n, q["question"], q["context"])
        t0 = time.time()
        resp = call_once(prompt)
        rec = {
            "qid": q["qid"],
            "n": n,
            "question": q["question"],
            "context": q["context"],
            "gold_cite": q["gold_cite"],
            "prompt_est_tokens": estimate_tokens(prompt),
            "latency_s": round(time.time() - t0, 2),
            "raw_text": extract_text(resp),
            "usage": resp.get("usage"),
            "stop_reason": resp.get("stop_reason"),
            "error": resp.get("_error"),
        }
        return rec

    with cf.ThreadPoolExecutor(max_workers=WORKERS) as ex, open(path, "a", encoding="utf-8") as f:
        for rec in ex.map(job, todo):
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
    print("group n=%d finished -> %s" % (n, path), flush=True)


def main() -> None:
    questions = build_questions()
    assert len(questions) == 100
    for n in GROUPS:
        run_group(n, questions)
    for n in GROUPS:
        print(n, "records:", len(done_qids(output_path(n))))


if __name__ == "__main__":
    main()
