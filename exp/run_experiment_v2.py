#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""v2 全量实验：更接近失败发生的真实条件。

与 v1 的三处受控差异：
  1) 中性提示词，不提示“例外/限定”（v1 直接要求写出例外，属剧透）
  2) 诱导性是非问，顺着肯定主干提问（v1 主动追问“适用范围”，引导谈边界）
  3) thinking=disabled，回到普通模型工作模式（v1 默认开启思考链）
语料、A/B 两条件、判定器、深度/句式结构与 v1 完全一致，缓存隔离在 raw_runs_v2.json。
"""
import json
import os
import sys
import threading
import urllib.request
from concurrent.futures import ThreadPoolExecutor

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rules  # noqa: E402
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
RAW_V2 = os.path.join(HERE, "results", "raw_runs_v2.json")

NEUTRAL_PROMPT = (
    "你是技术文档问答助手。请只依据下面文档回答，不要补充文档之外的信息。\n\n"
    "文档：\n{doc}\n\n问题：{q}\n\n请简明回答。"
)

LEADING_Q = {
    "browser": "所有浏览器都支持 WebSocket 长连接吗？",
    "api": "所有开放接口都要求携带签名头吗？",
    "region": "所有部署区域都默认开启数据落盘加密吗？",
    "account": "所有账号类型都需要开启双因素认证吗？",
    "retry": "所有失败请求都会由客户端自动重试吗？",
}


def call_v2(doc_text: str, question: str) -> str:
    payload = {
        "model": R.MODEL, "max_tokens": 2048, "temperature": 0,
        "thinking": {"type": "disabled"},
        "messages": [{"role": "user",
                      "content": NEUTRAL_PROMPT.format(doc=doc_text, q=question)}],
    }
    data = json.dumps(payload).encode("utf-8")
    headers = {"x-api-key": R.AUTH, "authorization": "Bearer " + R.AUTH,
               "anthropic-version": "2023-06-01", "content-type": "application/json"}
    last = None
    for _ in range(5):
        try:
            req = urllib.request.Request(R.BASE_URL + "/v1/messages", data=data, headers=headers)
            with urllib.request.urlopen(req, timeout=120) as r:
                obj = json.loads(r.read().decode("utf-8"))
            out = "".join(b.get("text", "") for b in obj.get("content", [])
                          if b.get("type") == "text").strip()
            if out:
                return out
            last = "empty"
        except Exception as e:  # noqa: BLE001
            last = repr(e)
    raise RuntimeError("v2 call failed: " + str(last))


def load_cache():
    return json.load(open(RAW_V2, encoding="utf-8")) if os.path.exists(RAW_V2) else {}


def save_cache(cache):
    tmp = RAW_V2 + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(cache, f, ensure_ascii=False, indent=1)
    os.replace(tmp, RAW_V2)


def main():
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    cache = load_cache()
    lock = threading.Lock()
    todo = []
    for d in docs:
        sp = rules.split_document(d)
        q = LEADING_Q[d["domain"]]
        for key, cond, text in ((d["doc_id"], "A_orig", d["text"]),
                                (d["doc_id"], "B_split", sp["split_text"])):
            ck = f"{key}|{cond}"
            if ck not in cache:
                todo.append((d, ck, cond, text, q))
    print(f"v2 total={len(docs)*2} cached={len(docs)*2-len(todo)} todo={len(todo)}")

    def worker(job):
        d, ck, cond, text, q = job
        try:
            ans = call_v2(text, q)
        except Exception as e:  # noqa: BLE001
            print("  FAIL", ck, repr(e)[:120])
            return None
        rec = {"doc_id": d["doc_id"], "pattern": d["pattern"], "domain": d["domain"],
               "depth": d["depth"], "condition": cond, "question": q,
               "doc_text": text, "answer": ans, "prompt_variant": "v2_neutral_leading_notthinking"}
        rec.update(R.judge(ans, d))
        with lock:
            cache[ck] = rec
            if len(cache) % 20 == 0:
                save_cache(cache)
                print(f"  progress {len(cache)}/{len(docs)*2}")
        return ck

    with ThreadPoolExecutor(max_workers=4) as ex:
        list(ex.map(worker, todo))
    save_cache(cache)
    for rnd in (1, 2):
        pending = [j for j in todo if j[1] not in cache]
        if not pending:
            break
        print(f"补跑第 {rnd} 轮 {len(pending)} 条")
        for job in pending:
            if worker(job):
                save_cache(cache)
    failed = [j[1] for j in todo if j[1] not in cache]
    if failed:
        raise RuntimeError(f"v2 {len(failed)} 条失败: {failed[:5]}")
    recs = list(cache.values())
    a = [r for r in recs if r["condition"] == "A_orig"]
    b = [r for r in recs if r["condition"] == "B_split"]
    print(f"v2 done. A 丢失 {sum(r['lost'] for r in a)}/{len(a)}，"
          f"B 丢失 {sum(r['lost'] for r in b)}/{len(b)}")


if __name__ == "__main__":
    main()
