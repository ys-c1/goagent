#!/usr/bin/env python3
"""表格序列化实验的模型调用端。

读取 plan.json 里的每个条目，调用 Anthropic 兼容端点，
把原文、思考、stop_reason 与 usage 原样存盘，供 analyze 子命令统计。
只依赖标准库；凭据全部取自环境变量，不写入任何文件。
"""
import argparse
import concurrent.futures
import json
import os
import sys
import time
import urllib.error
import urllib.request

SYSTEM = "你是严谨的表格结构解析器。只输出一个 JSON 对象，不要 Markdown 围栏，不要解释。"


def headers():
    tok = os.environ["ANTHROPIC_AUTH_TOKEN"]
    h = {
        "content-type": "application/json",
        "x-api-key": tok,
        "authorization": "Bearer " + tok,
        "anthropic-version": "2023-06-01",
    }
    custom = os.environ.get("ANTHROPIC_CUSTOM_HEADERS", "")
    for line in custom.splitlines():
        line = line.strip()
        if not line:
            continue
        k, _, v = line.partition(":")
        h[k.strip()] = v.strip()
    return h


def call(item, base, model, max_tokens, temperature, retries=4):
    body = {
        "model": model,
        "max_tokens": max_tokens,
        "temperature": temperature,
        "system": SYSTEM,
        "messages": [{"role": "user", "content": item["prompt"]}],
    }
    data = json.dumps(body, ensure_ascii=False).encode("utf-8")
    url = base.rstrip("/") + "/v1/messages"
    last = None
    for attempt in range(retries):
        req = urllib.request.Request(url, data=data, headers=headers(), method="POST")
        t0 = time.time()
        try:
            with urllib.request.urlopen(req, timeout=600) as r:
                d = json.loads(r.read())
            text = "".join(b.get("text", "") for b in d.get("content", []) if b.get("type") == "text")
            think = "".join(b.get("thinking", "") for b in d.get("content", []) if b.get("type") == "thinking")
            u = d.get("usage") or {}
            return {
                "id": item["id"],
                "status": 200,
                "text": text,
                "thinking_len": len(think),
                "stop_reason": d.get("stop_reason"),
                "usage": {"input_tokens": u.get("input_tokens", 0), "output_tokens": u.get("output_tokens", 0)},
                "latency_s": round(time.time() - t0, 1),
                "attempt": attempt + 1,
            }
        except urllib.error.HTTPError as e:
            body = e.read().decode("utf-8", "replace")[:300]
            last = {"id": item["id"], "status": e.code, "error": body, "attempt": attempt + 1,
                    "latency_s": round(time.time() - t0, 1)}
            if e.code in (408, 409, 429) or e.code >= 500:
                time.sleep(2 * (attempt + 1))
                continue
            return last
        except Exception as e:  # 网络中断、超时
            last = {"id": item["id"], "status": -1, "error": repr(e)[:300], "attempt": attempt + 1,
                    "latency_s": round(time.time() - t0, 1)}
            time.sleep(2 * (attempt + 1))
    return last


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--plan", default="artifacts/tableser/plan.json")
    ap.add_argument("--out", default="artifacts/tableser/responses.json")
    ap.add_argument("--workers", type=int, default=3)
    ap.add_argument("--limit", type=int, default=0, help="只跑前 N 条，用于冒烟")
    ap.add_argument("--resume", action="store_true", help="复用已有应答，只补缺失")
    args = ap.parse_args()

    plan = json.load(open(args.plan, encoding="utf-8"))
    items = plan["items"]
    if args.limit:
        items = items[: args.limit]

    done = {}
    if args.resume and os.path.exists(args.out):
        for r in json.load(open(args.out, encoding="utf-8")):
            if r.get("status") == 200:
                done[r["id"]] = r
    todo = [it for it in items if it["id"] not in done]
    print(f"plan={len(plan['items'])} run={len(items)} cached={len(done)} todo={len(todo)}", flush=True)

    base = os.environ["ANTHROPIC_BASE_URL"]
    results = dict(done)
    t0 = time.time()
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as ex:
        futs = {ex.submit(call, it, base, plan["model"], plan["max_tokens"], plan["temperature"]): it for it in todo}
        for n, fut in enumerate(concurrent.futures.as_completed(futs), 1):
            r = fut.result()
            results[r["id"]] = r
            if n % 10 == 0 or r.get("status") != 200:
                print(f"  {n}/{len(todo)} {r['id']} status={r.get('status')} {r.get('latency_s')}s", flush=True)

    ordered = [results[it["id"]] for it in plan["items"] if it["id"] in results]
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(ordered, f, ensure_ascii=False, indent=2)
    ok = sum(1 for r in ordered if r.get("status") == 200)
    print(f"wrote {args.out}: {len(ordered)} responses, {ok} ok, {time.time()-t0:.0f}s", flush=True)
    if ok != len(ordered):
        sys.exit(1)


if __name__ == "__main__":
    main()
