#!/usr/bin/env python3
"""量纲命名实验驱动：同一意图下，对比参数名是否带单位时模型的填值。

仅用标准库；网关地址与凭证从环境变量读取。
原始响应逐条写入 artifacts/call_log.jsonl，作为调用日志供独立核对。
"""
import json
import os
import time
import urllib.request
import urllib.error

BASE = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
TOKEN = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = "auto_model/urm"
HEADERS_PAIRS = [
    ("x-feedback-uid", os.environ.get("FEEDBACK_UID", "reczz28gcQpT3jVP")),
    ("x-feedback-side", os.environ.get("FEEDBACK_SIDE", "B")),
]
LOG_PATH = os.path.join(os.path.dirname(__file__), "..", "artifacts", "call_log.jsonl")
TRIALS = 20

# 六个示例参数：四个时间量纲、两个长度量纲。
# ambiguity: 参数名的单位歧义度，按真实代码库中该名字常见的单位惯例数量打分（1-4）。
PARAMS = [
    {
        "key": "timeout", "dim": "time", "ambiguity": 4,
        "tool": "set_timer",
        "desc_a": "超时时间",
        "desc_b": "超时时间，单位由参数名给出",
        "suffix": "_ms", "unit": "ms",
        "human": "3 秒", "expected": 3000,
        "user": "调用下游服务，请调用 {tool}，要求超时时间为 3 秒。",
    },
    {
        "key": "interval", "dim": "time", "ambiguity": 4,
        "tool": "poll_queue",
        "desc_a": "轮询间隔",
        "desc_b": "轮询间隔，单位由参数名给出",
        "suffix": "_ms", "unit": "ms",
        "human": "3 秒", "expected": 3000,
        "user": "拉取消息队列，请调用 {tool}，要求轮询间隔为 3 秒。",
    },
    {
        "key": "retry_delay", "dim": "time", "ambiguity": 3,
        "tool": "schedule_retry",
        "desc_a": "重试延迟",
        "desc_b": "重试延迟，单位由参数名给出",
        "suffix": "_ms", "unit": "ms",
        "human": "3 秒", "expected": 3000,
        "user": "请求失败后准备重试，请调用 {tool}，要求重试延迟为 3 秒。",
    },
    {
        "key": "ttl", "dim": "time", "ambiguity": 1,
        "tool": "cache_put",
        "desc_a": "缓存存活时间",
        "desc_b": "缓存存活时间，单位由参数名给出",
        "suffix": "_ms", "unit": "ms",
        "human": "3 秒", "expected": 3000,
        "user": "写入一条缓存，请调用 {tool}，要求数据存活时间为 3 秒。",
    },
    {
        "key": "width", "dim": "length", "ambiguity": 3,
        "tool": "render_banner",
        "desc_a": "图片宽度",
        "desc_b": "图片宽度，单位由参数名给出",
        "suffix": "_px", "unit": "px",
        "human": "3 像素", "expected": 3,
        "user": "生成一张横幅图片，请调用 {tool}，要求图片宽度为 3 像素。",
    },
    {
        "key": "distance", "dim": "length", "ambiguity": 2,
        "tool": "route_alert",
        "desc_a": "提醒距离",
        "desc_b": "提醒距离，单位由参数名给出",
        "suffix": "_m", "unit": "m",
        "human": "3 米", "expected": 3,
        "user": "做配送路径规划，请调用 {tool}，要求在距离目的地 3 米时提醒。",
    },
]


def build_schema(param, condition):
    name = param["key"] if condition == "A_bare" else param["key"] + param["suffix"]
    desc = param["desc_a"] if condition == "A_bare" else param["desc_b"]
    return {
        "name": param["tool"],
        "description": "执行一个操作。",
        "input_schema": {
            "type": "object",
            "properties": {name: {"type": "integer", "description": desc}},
            "required": [name],
        },
    }, name


def call_once(param, condition, trial):
    schema, arg_name = build_schema(param, condition)
    body = {
        "model": MODEL,
        "max_tokens": 2000,
        "temperature": 1.0,
        "tools": [schema],
        "tool_choice": {"type": "tool", "name": param["tool"]},
        "messages": [{"role": "user", "content": param["user"].format(tool=param["tool"])}],
    }
    req = urllib.request.Request(
        BASE + "/v1/messages",
        data=json.dumps(body).encode("utf-8"),
        headers={
            "content-type": "application/json",
            "anthropic-version": "2023-06-01",
            "authorization": "Bearer " + TOKEN,
            **dict(HEADERS_PAIRS),
        },
        method="POST",
    )
    last_err = None
    for attempt in range(3):
        try:
            with urllib.request.urlopen(req, timeout=90) as resp:
                payload = json.loads(resp.read().decode("utf-8"))
            tool_input = {}
            for block in payload.get("content", []):
                if block.get("type") == "tool_use":
                    tool_input = block.get("input", {}) or {}
            return {
                "ts": time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime()),
                "param": param["key"],
                "dim": param["dim"],
                "ambiguity": param["ambiguity"],
                "condition": condition,
                "trial": trial,
                "tool": param["tool"],
                "arg_name": arg_name,
                "declared_unit": None if condition == "A_bare" else param["unit"],
                "human_intent": param["human"],
                "expected_value": param["expected"],
                "raw_input": tool_input,
                "model": payload.get("model"),
                "stop_reason": payload.get("stop_reason"),
                "usage": payload.get("usage"),
            }
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError) as exc:
            last_err = repr(exc)
            time.sleep(2 * (attempt + 1))
    return {"param": param["key"], "condition": condition, "trial": trial, "error": last_err}


def main():
    os.makedirs(os.path.dirname(LOG_PATH), exist_ok=True)
    total = len(PARAMS) * 2 * TRIALS
    done = 0
    with open(LOG_PATH, "w", encoding="utf-8") as logf:
        for param in PARAMS:
            for condition in ("A_bare", "B_unit_suffix"):
                for trial in range(TRIALS):
                    rec = call_once(param, condition, trial)
                    logf.write(json.dumps(rec, ensure_ascii=False) + "\n")
                    logf.flush()
                    done += 1
                    val = rec.get("raw_input", {}).get(rec.get("arg_name", "")) if "raw_input" in rec else "ERR"
                    print(f"[{done}/{total}] {param['key']:<11} {condition} #{trial:<2} -> {val}", flush=True)
    print("log:", os.path.abspath(LOG_PATH))


if __name__ == "__main__":
    main()
