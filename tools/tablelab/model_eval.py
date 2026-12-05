#!/usr/bin/env python3
"""tablelab 真实模型列识别评测器。

读取 cmd/tablelab cases 子命令产出的 cases.jsonl，对每个块调用本会话
同款 Anthropic 兼容网关（配置取自 ANTHROPIC_* 环境变量），让模型执行
“只看块文本、按从左到右顺序重建列名”的任务，把原始判定写入 verdicts.jsonl。

特性：
- 仅用标准库；并发调用；失败重试；
- 断点续跑：已在 verdicts 中的 case_id 跳过；
- 保存模型原始文本与用量，供人工复核与 Go 侧打分。

用法：
  python3 tools/tablelab/model_eval.py <cases.jsonl> <verdicts.jsonl> [--workers 8] [--limit N]
"""
import json
import os
import re
import sys
import time
import threading
import urllib.request
import urllib.error
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

PROMPT_VERSION = "table-column-recog-v1"

PROMPT_TEMPLATE = """你是表格结构识别器。下面给你一段从表格中切出的文本块。该块可能包含表头行，也可能因跨块按字符切分而缺少表头、只剩数据行，甚至首行是被窗口截断的残行。

任务：按单元格从左到右的列顺序，判断每一列的列名。
规则：
1. 若块内含有表头行，或含有 CSV 表头、JSON 键、“列名=值”记录键，必须直接使用其中的列名原文并保持顺序。
2. 若没有表头，根据每列单元格的内容类型、取值范围与语义推断最可能的列名；两个同为数字的列要结合取值范围/业务含义区分，无法确定时给出最合理猜测。
3. 输出列数必须与数据行从左到右的字段数一致。

只输出一个 JSON 对象，不要输出解释，不要使用 markdown 代码围栏：
{"columns": ["第1列列名", "第2列列名"], "has_header": true, "confidence": 0.0}

文本块开始：
<<<CHUNK>>>
__CHUNK__
<<<END CHUNK>>>"""


def gateway_config():
    base = os.environ.get("ANTHROPIC_BASE_URL", "http://127.0.0.1:18899").rstrip("/")
    token = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
    model = os.environ.get("ANTHROPIC_MODEL", "auto_model/urm")
    headers = {
        "content-type": "application/json",
        "anthropic-version": "2023-06-01",
        "authorization": f"Bearer {token}",
        "x-api-key": token,
    }
    # 评测网关的自定义头（x-feedback-uid / x-feedback-side），形如 "k: v\nk: v"
    custom = os.environ.get("ANTHROPIC_CUSTOM_HEADERS", "")
    for line in custom.splitlines():
        if ":" in line:
            k, v = line.split(":", 1)
            headers[k.strip()] = v.strip()
    return base, model, headers


def extract_text(resp_json):
    parts = []
    for block in resp_json.get("content", []):
        if block.get("type") == "text":
            parts.append(block.get("text", ""))
    return "\n".join(parts).strip()


def parse_columns(text):
    """从模型文本中稳健抽取 columns/has_header/confidence。"""
    if not text:
        return None, "", "empty response"
    s = text.strip()
    s = re.sub(r"^```(?:json)?\s*", "", s)
    s = re.sub(r"\s*```$", "", s)
    start, end = s.find("{"), s.rfind("}")
    if start == -1 or end <= start:
        return None, text, "no json object found"
    obj_text = s[start:end + 1]
    try:
        obj = json.loads(obj_text)
    except json.JSONDecodeError as e:
        return None, text, f"json decode: {e}"
    cols = obj.get("columns")
    if not isinstance(cols, list) or not all(isinstance(c, str) for c in cols):
        return None, text, "columns missing or not list[str]"
    out = {"columns": [c.strip() for c in cols]}
    if isinstance(obj.get("has_header"), bool):
        out["has_header"] = obj["has_header"]
    if isinstance(obj.get("confidence"), (int, float)):
        out["confidence"] = float(obj["confidence"])
    return out, text, ""


def call_model(case, cfg, timeout=180):
    """以 SSE 流式调用网关并只收集 text_delta 正文。

    该网关对非流式长推理请求会缓冲到超时（实测歧义用例 >280s 无响应），
    流式下思考增量持续到达、约 65s 可完成，因此统一走 stream=true。
    """
    base, model, headers = cfg
    prompt = PROMPT_TEMPLATE.replace("__CHUNK__", case["chunk_text"])
    body = {
        "model": model,
        "max_tokens": 8192,
        "stream": True,
        "messages": [{"role": "user", "content": prompt}],
    }
    data = json.dumps(body).encode("utf-8")
    last_err = ""
    for attempt in range(3):
        text_parts = []
        think_chars = 0
        usage = {}
        stop_reason = None
        try:
            req = urllib.request.Request(base + "/v1/messages", data=data, headers=headers, method="POST")
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            with opener.open(req, timeout=240) as resp:
                for raw in resp:
                    line = raw.decode("utf-8", "replace").strip()
                    if not line.startswith("data:"):
                        continue
                    payload = line[5:].strip()
                    if payload == "[DONE]":
                        break
                    try:
                        ev = json.loads(payload)
                    except json.JSONDecodeError:
                        continue
                    etype = ev.get("type")
                    if etype == "message_start":
                        model = ev.get("message", {}).get("model", model)
                    elif etype == "content_block_delta":
                        d = ev.get("delta", {})
                        if d.get("type") == "text_delta" and d.get("text"):
                            text_parts.append(d["text"])
                        elif d.get("type") == "thinking_delta" and d.get("thinking"):
                            think_chars += len(d["thinking"])
                    elif etype == "message_delta":
                        if ev.get("usage"):
                            usage = ev["usage"]
                        stop_reason = ev.get("delta", {}).get("stop_reason", stop_reason)
                    elif etype == "error":
                        raise RuntimeError(f"stream error event: {str(ev)[:200]}")
            text = "".join(text_parts).strip()
            parsed, raw_text, perr = parse_columns(text)
            if parsed is not None:
                return {
                    "case_id": case["case_id"],
                    "ok": True,
                    "model": model,
                    "prompt_version": PROMPT_VERSION,
                    "raw_text": raw_text[:4000],
                    "parsed_columns": parsed["columns"],
                    "has_header": parsed.get("has_header"),
                    "confidence": parsed.get("confidence"),
                    "parse_error": "",
                    "usage": usage,
                    "stop_reason": stop_reason,
                    "thinking_chars": think_chars,
                    "error": "",
                }
            # 空正文/解析失败：多半是思考耗尽预算，退避后重试（预算已提高）。
            last_err = f"empty/unparseable (stop={stop_reason}, think_chars={think_chars}): {perr}"
            time.sleep(2 ** (attempt + 1))
        except urllib.error.HTTPError as e:
            last_err = f"HTTP {e.code}: {e.read()[:300]!r}"
            if e.code in (429, 500, 502, 503, 504):
                time.sleep(2 ** (attempt + 1))
                continue
            break
        except Exception as e:  # network/timeout/stream
            last_err = f"{type(e).__name__}: {e}"
            time.sleep(2 ** (attempt + 1))
    return {
        "case_id": case["case_id"], "ok": False, "model": cfg[1],
        "prompt_version": PROMPT_VERSION, "raw_text": "", "parsed_columns": [],
        "has_header": None, "confidence": None, "parse_error": "", "usage": {},
        "stop_reason": None, "thinking_chars": 0, "error": last_err,
    }


def main():
    if len(sys.argv) < 3:
        print(__doc__)
        sys.exit(2)
    cases_path, verdicts_path = Path(sys.argv[1]), Path(sys.argv[2])
    workers = 12
    limit = None
    if "--workers" in sys.argv:
        workers = int(sys.argv[sys.argv.index("--workers") + 1])
    if "--limit" in sys.argv:
        limit = int(sys.argv[sys.argv.index("--limit") + 1])

    cases = [json.loads(l) for l in cases_path.read_text(encoding="utf-8").splitlines() if l.strip()]
    if limit is not None:
        cases = cases[:limit]

    # 续跑：仅跳过“已有成功判定”的用例；失败/解析失败的用例重跑，
    # 追加新行，Go 侧 LoadVerdicts 按 case_id 取最后一条。
    last_verdict = {}
    if verdicts_path.exists():
        for l in verdicts_path.read_text(encoding="utf-8").splitlines():
            if l.strip():
                try:
                    v = json.loads(l)
                    last_verdict[v["case_id"]] = v
                except Exception:
                    pass
    done = {cid for cid, v in last_verdict.items() if v.get("ok")}
    todo = [c for c in cases if c["case_id"] not in done]
    print(f"cases={len(cases)} already_ok={len(done & {c['case_id'] for c in cases})} todo={len(todo)} workers={workers}")

    cfg = gateway_config()
    verdicts_path.parent.mkdir(parents=True, exist_ok=True)
    meta = {
        "prompt_version": PROMPT_VERSION,
        "prompt": PROMPT_TEMPLATE,
        "base_url": cfg[0],
        "model_env": cfg[1],
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "n_cases": len(cases),
    }
    (verdicts_path.parent / "model_meta.json").write_text(
        json.dumps(meta, ensure_ascii=False, indent=2), encoding="utf-8")
    (verdicts_path.parent / "prompt.txt").write_text(PROMPT_TEMPLATE, encoding="utf-8")

    lock = threading.Lock()
    n_ok = n_fail = 0
    t0 = time.time()
    with verdicts_path.open("a", encoding="utf-8") as out, ThreadPoolExecutor(max_workers=workers) as ex:
        futs = {ex.submit(call_model, c, cfg): c for c in todo}
        for fut in as_completed(futs):
            v = fut.result()
            with lock:
                out.write(json.dumps(v, ensure_ascii=False) + "\n")
                out.flush()
                if v["ok"]:
                    n_ok += 1
                else:
                    n_fail += 1
                finished = n_ok + n_fail
                if finished % 10 == 0 or finished == len(todo):
                    print(f"  progress {finished}/{len(todo)} ok={n_ok} fail={n_fail} elapsed={time.time()-t0:.0f}s", flush=True)
    print(f"done. new_ok={n_ok} new_fail={n_fail} verdicts={verdicts_path}")
    if n_fail:
        print("WARNING: some calls failed; rerun to resume/retry (failed ids are recorded but not skipped? they ARE written)")


if __name__ == "__main__":
    main()
