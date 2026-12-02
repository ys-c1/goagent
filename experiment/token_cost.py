#!/usr/bin/env python3
"""配对 token 成本测量：除参数名外完全相同的两份 schema，各发 N 次取 input_tokens 分布。

不使用缓存控制头；结果按配对输出，报告中位数差与区间，避免把网关侧缓存波动当成命名成本。
"""
import json
import os
import statistics
import urllib.request

BASE = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
TOKEN = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = "auto_model/urm"
N = 8

PARAMS = [
    ("timeout", "超时时间", "_ms"), ("interval", "轮询间隔", "_ms"),
    ("retry_delay", "重试延迟", "_ms"), ("ttl", "缓存存活时间", "_ms"),
    ("width", "图片宽度", "_px"), ("distance", "提醒距离", "_m"),
]


def one(name, desc):
    body = {
        "model": MODEL, "max_tokens": 1024, "temperature": 0.0,
        "tools": [{"name": "probe_tool", "description": "执行一个操作。",
                   "input_schema": {"type": "object",
                                    "properties": {name: {"type": "integer", "description": desc}},
                                    "required": [name]}}],
        "tool_choice": {"type": "tool", "name": "probe_tool"},
        "messages": [{"role": "user", "content": "请调用工具，参数按描述填写一个示例值。"}],
    }
    req = urllib.request.Request(
        BASE + "/v1/messages", data=json.dumps(body).encode(),
        headers={"content-type": "application/json", "anthropic-version": "2023-06-01",
                 "authorization": "Bearer " + TOKEN,
                 "x-feedback-uid": "reczz28gcQpT3jVP", "x-feedback-side": "B"},
        method="POST")
    with urllib.request.urlopen(req, timeout=90) as resp:
        p = json.loads(resp.read().decode())
    u = p["usage"]
    return u["input_tokens"], u.get("cache_read_input_tokens", 0), u.get("cache_creation_input_tokens", 0)


def main():
    out = {}
    for bare, desc, suffix in PARAMS:
        a_vals, b_vals = [], []
        for _ in range(N):
            a_vals.append(one(bare, desc))
            b_vals.append(one(bare + suffix, desc))
        # 仅统计无缓存命中的配对，避免缓存污染
        clean = [(x[0], y[0]) for x, y in zip(a_vals, b_vals)
                 if x[1] == 0 and y[1] == 0 and x[2] == 0 and y[2] == 0]
        diffs = [y - x for x, y in clean]
        out[bare] = {
            "pairs_clean": len(clean),
            "bare_median": statistics.median(x for x, _ in clean) if clean else None,
            "suffixed_median": statistics.median(y for _, y in clean) if clean else None,
            "delta_tokens": statistics.median(diffs) if diffs else None,
            "delta_min": min(diffs) if diffs else None,
            "delta_max": max(diffs) if diffs else None,
        }
        print(bare, out[bare])
    path = os.path.join(os.path.dirname(__file__), "..", "artifacts", "token_cost.json")
    json.dump(out, open(path, "w"), ensure_ascii=False, indent=2)
    print("wrote", os.path.abspath(path))


if __name__ == "__main__":
    main()
