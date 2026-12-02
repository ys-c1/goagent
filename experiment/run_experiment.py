# -*- coding: utf-8 -*-
"""真实 LLM 工具选择实验。

设计：6 工具对 × 4 描述变体(V0-V3) × 10 查询 × 3 重复 = 720 次 tool_use 调用。
每次只暴露同一工具对的两个工具，模型必须二选一并填参数。
全部调用逐条写入 call_log.jsonl，供 analyze.py 独立复核。
"""
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor, as_completed

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from tools_data import PAIRS, VARIANTS  # noqa: E402

BASE_URL = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
AUTH = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
MODEL = os.environ.get("ANTHROPIC_MODEL", "")
REPLICATES = 3
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "artifacts", "call_log.jsonl")

SYSTEM_PROMPT = (
    "你是工具路由助手。系统只提供两个工具，你必须从中选择且只选择一个来完成用户请求，"
    "并按该工具的参数要求填入从用户请求中提取的真实参数值，直接发起 tool_use 调用，"
    "不要输出解释文字，不要调用两个工具。"
)

STOP = set("的了是在与和及或等中为对按把将被把向于这那一")

def tokenize(text):
    """粗分词：英文/数字串整体成词，中文按 2-gram 切词，去标点与停用字。"""
    tokens = []
    for m in re.findall(r"[A-Za-z0-9_]+|[一-鿿]+", text):
        if re.fullmatch(r"[A-Za-z0-9_]+", m):
            tokens.append(m.lower())
        else:
            chars = [c for c in m if c not in STOP]
            if len(chars) == 1:
                tokens.append(chars[0])
            else:
                tokens += ["".join(chars[i:i + 2]) for i in range(len(chars) - 1)]
    return tokens


def jaccard(a, b):
    sa, sb = set(tokenize(a)), set(tokenize(b))
    if not sa or not sb:
        return 0.0
    return len(sa & sb) / len(sa | sb)


def overlap_metrics(desc_a, desc_b):
    sa, sb = set(tokenize(desc_a)), set(tokenize(desc_b))
    inter = len(sa & sb)
    return {
        "jaccard": round(jaccard(desc_a, desc_b), 4),
        "shared_ratio_a": round(inter / len(sa), 4) if sa else 0.0,  # 共有词占 A 的比例
        "shared_ratio_b": round(inter / len(sb), 4) if sb else 0.0,
        "shared_terms": inter,
        "len_a_chars": len(desc_a),
        "len_b_chars": len(desc_b),
    }


def call_api(tools, user_query, timeout=180):
    body = {
        "model": MODEL,
        "max_tokens": 1024,
        "system": SYSTEM_PROMPT,
        "tools": tools,
        "messages": [{"role": "user", "content": user_query}],
    }
    headers = {
        "x-api-key": AUTH,
        "authorization": "Bearer " + AUTH,
        "anthropic-version": "2023-06-01",
        "content-type": "application/json",
    }
    req = urllib.request.Request(BASE_URL + "/v1/messages",
                                 data=json.dumps(body).encode(), headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.load(resp)


def with_retry(tools, query, attempts=4):
    last = None
    for i in range(attempts):
        try:
            return call_api(tools, query)
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError) as e:
            last = e
            time.sleep(2 ** i * 1.5)
    raise last


def build_jobs():
    jobs = []
    for pair in PAIRS:
        shared = pair["shared_arg"]
        for variant in VARIANTS:
            tools = []
            for side in ("A", "B"):
                t = pair["tools"][side]
                tools.append({
                    "name": pair["neutral_names"][side],
                    "description": t[variant],
                    "input_schema": {
                        "type": "object",
                        "properties": {shared: {"type": "string"}},
                        "required": [shared],
                    },
                })
            for qi, (query, want_side, want_arg) in enumerate(pair["queries"]):
                for rep in range(REPLICATES):
                    jobs.append({
                        "pair_id": pair["id"],
                        "theme": pair["theme"],
                        "variant": variant,
                        "query_index": qi,
                        "replicate": rep,
                        "query": query,
                        "want_tool": pair["neutral_names"][want_side],
                        "want_arg_field": shared,
                        "want_arg_value": want_arg,
                        "tools": tools,
                    })
    return jobs


def run_job(job):
    resp = with_retry(job["tools"], job["query"])
    tool_uses = [b for b in resp.get("content", []) if b.get("type") == "tool_use"]
    chosen = tool_uses[0]["name"] if tool_uses else None
    args = tool_uses[0].get("input", {}) if tool_uses else {}
    correct_tool = chosen == job["want_tool"]
    # 参数核对：选中正确工具时，必填字段存在且值包含期望标识
    arg_ok = False
    arg_value = None
    if correct_tool:
        arg_value = args.get(job["want_arg_field"])
        arg_ok = bool(arg_value) and job["want_arg_value"] in str(arg_value)
    return {
        "pair_id": job["pair_id"],
        "theme": job["theme"],
        "variant": job["variant"],
        "query_index": job["query_index"],
        "replicate": job["replicate"],
        "query": job["query"],
        "want_tool": job["want_tool"],
        "chosen_tool": chosen,
        "tool_use_count": len(tool_uses),
        "args": args,
        "want_arg_field": job["want_arg_field"],
        "want_arg_value": job["want_arg_value"],
        "arg_value": arg_value,
        "correct_tool": correct_tool,
        "arg_ok": arg_ok,
        "selection_error": not correct_tool,           # 选错工具
        "param_error": correct_tool and not arg_ok,    # 选对但参数不对
        "usage": resp.get("usage", {}),
        "stop_reason": resp.get("stop_reason"),
        "ts": time.strftime("%Y-%m-%dT%H:%M:%S"),
    }


def main():
    jobs = build_jobs()
    print(f"total jobs: {len(jobs)}")
    done = 0
    os.makedirs(os.path.dirname(OUT), exist_ok=True)
    with open(OUT, "w", encoding="utf-8") as f, ThreadPoolExecutor(max_workers=8) as pool:
        futures = {pool.submit(run_job, j): j for j in jobs}
        for fut in as_completed(futures):
            rec = fut.result()
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
            done += 1
            if done % 25 == 0 or done == len(jobs):
                print(f"progress {done}/{len(jobs)}")
    print("done ->", OUT)


if __name__ == "__main__":
    main()
