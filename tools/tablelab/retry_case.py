#!/usr/bin/env python3
"""对单个失败用例用更高 max_tokens 做流式重试，并把判定追加到 verdicts.jsonl。

用法：python3 tools/tablelab/retry_case.py <cases.jsonl> <verdicts.jsonl> <case_id> [max_tokens]
"""
import json
import sys
import time
import urllib.request
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import model_eval as me  # noqa: E402


def call_high_budget(case, cfg, max_tokens, timeout=600):
    base, model, headers = cfg
    prompt = me.PROMPT_TEMPLATE.replace("__CHUNK__", case["chunk_text"])
    body = {"model": model, "max_tokens": max_tokens, "stream": True,
            "messages": [{"role": "user", "content": prompt}]}
    data = json.dumps(body).encode("utf-8")
    req = urllib.request.Request(base + "/v1/messages", data=data, headers=headers, method="POST")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    text_parts, think_chars, usage, stop = [], 0, {}, None
    t0 = time.time()
    with opener.open(req, timeout=timeout) as resp:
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
            if ev.get("type") == "content_block_delta":
                d = ev.get("delta", {})
                if d.get("type") == "text_delta" and d.get("text"):
                    text_parts.append(d["text"])
                elif d.get("type") == "thinking_delta" and d.get("thinking"):
                    think_chars += len(d["thinking"])
            elif ev.get("type") == "message_delta":
                if ev.get("usage"):
                    usage = ev["usage"]
                stop = ev.get("delta", {}).get("stop_reason", stop)
    text = "".join(text_parts).strip()
    parsed, raw_text, perr = me.parse_columns(text)
    print(f"elapsed={time.time()-t0:.0f}s stop={stop} think_chars={think_chars} "
          f"ok={parsed is not None} cols={parsed['columns'] if parsed else None} perr={perr}", flush=True)
    return {
        "case_id": case["case_id"], "ok": parsed is not None, "model": model,
        "prompt_version": me.PROMPT_VERSION, "raw_text": raw_text[:4000],
        "parsed_columns": parsed["columns"] if parsed else [],
        "has_header": parsed.get("has_header") if parsed else None,
        "confidence": parsed.get("confidence") if parsed else None,
        "parse_error": perr, "usage": usage, "stop_reason": stop,
        "thinking_chars": think_chars,
        "error": "" if parsed is not None else f"high-budget retry empty: stop={stop} think={think_chars}",
    }


def main():
    cases_path, verdicts_path, case_id = sys.argv[1], sys.argv[2], sys.argv[3]
    max_tokens = int(sys.argv[4]) if len(sys.argv) > 4 else 16384
    cases = [json.loads(l) for l in Path(cases_path).read_text(encoding="utf-8").splitlines() if l.strip()]
    case = next(c for c in cases if c["case_id"] == case_id)
    v = call_high_budget(case, me.gateway_config(), max_tokens)
    with Path(verdicts_path).open("a", encoding="utf-8") as f:
        f.write(json.dumps(v, ensure_ascii=False) + "\n")
    print("appended verdict for", case_id, "ok=", v["ok"])


if __name__ == "__main__":
    main()
