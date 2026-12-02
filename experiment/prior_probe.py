#!/usr/bin/env python3
"""单位先验探针：不提供工具 schema 的单位信息，直接诱发模型对裸参数名的单位假设。

目的：直接测量报告 §1.1 形式化中的 P(U=u|n)，用实测分布计算
  - 单位分布熵 H(n)（实测歧义度，替代人工打分）
  - 非声明单位先验质量（预测误解率）
从而在不依赖工具调用成败的前提下检验"误解率与歧义度正相关"。
结果写入 artifacts/prior_probe.jsonl。
"""
import json
import os
import time
import urllib.request
import urllib.error
from concurrent.futures import ThreadPoolExecutor

BASE = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
TOKEN = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = "auto_model/urm"
LOG_PATH = os.path.join(os.path.dirname(__file__), "..", "artifacts", "prior_probe.jsonl")
TRIALS = 20

PROBES = [
    ("timeout", "超时时间", "time", "ms", 4),
    ("interval", "轮询间隔", "time", "ms", 4),
    ("retry_delay", "重试延迟", "time", "ms", 3),
    ("ttl", "缓存存活时间", "time", "ms", 1),
    ("width", "图片宽度", "length", "px", 3),
    ("distance", "提醒距离", "length", "m", 2),
]

PROMPT = (
    "工具 schema 中有一个整数参数，定义如下，描述里没有写单位。\n"
    "参数名：{name}\n描述：{desc}\n"
    "请仅凭参数名与描述，判断调用者填值时最可能使用的计量单位，"
    "并把单位符号按国际常用缩写给出（例如 ms、s、px、m、km）。\n"
    "只输出一个 JSON 对象，格式为 {{\"unit\": \"单位符号\"}}，不要输出其他内容。"
)


def call_once(name, desc, trial):
    body = {
        "model": MODEL,
        "max_tokens": 1500,
        "temperature": 1.0,
        "response_format": {"type": "json_object"},
        "messages": [{"role": "user", "content": PROMPT.format(name=name, desc=desc)}],
    }
    req = urllib.request.Request(
        BASE + "/v1/messages",
        data=json.dumps(body).encode("utf-8"),
        headers={
            "content-type": "application/json",
            "anthropic-version": "2023-06-01",
            "authorization": "Bearer " + TOKEN,
            "x-feedback-uid": os.environ.get("FEEDBACK_UID", "reczz28gcQpT3jVP"),
            "x-feedback-side": os.environ.get("FEEDBACK_SIDE", "B"),
        },
        method="POST",
    )
    last = None
    for attempt in range(4):
        try:
            with urllib.request.urlopen(req, timeout=90) as resp:
                payload = json.loads(resp.read().decode("utf-8"))
            text = "".join(b.get("text", "") for b in payload.get("content", []) if b.get("type") == "text")
            unit = None
            if text.strip():
                try:
                    unit = json.loads(text.strip()).get("unit")
                except json.JSONDecodeError:
                    unit = None
            if unit:  # 成功拿到单位才返回，否则重试
                return {
                    "ts": time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime()),
                    "param": name, "trial": trial, "raw_text": text.strip(),
                    "unit_raw": unit, "model": payload.get("model"),
                    "attempts": attempt + 1,
                }
            last = "empty_or_unparsed:" + text[:60]
            time.sleep(1.5 * (attempt + 1))
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError) as exc:
            last = repr(exc)
            time.sleep(2 * (attempt + 1))
    return {"param": name, "trial": trial, "error": last, "unit_raw": None}


def main():
    total = len(PROBES) * TRIALS
    jobs = [(name, desc, dim, declared, amb, trial)
            for name, desc, dim, declared, amb in PROBES
            for trial in range(TRIALS)]

    def work(job):
        name, desc, dim, declared, amb, trial = job
        rec = call_once(name, desc, trial)
        rec.update({"dim": dim, "declared_unit": declared, "ambiguity_hand": amb})
        return rec

    done = 0
    with open(LOG_PATH, "w", encoding="utf-8") as f, ThreadPoolExecutor(max_workers=6) as pool:
        for rec in pool.map(work, jobs):
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
            done += 1
            print(f"[{done}/{total}] {rec['param']:<12} #{rec['trial']:<2} -> "
                  f"{rec.get('unit_raw') or rec.get('error')}", flush=True)
    print("log:", os.path.abspath(LOG_PATH))


if __name__ == "__main__":
    main()
