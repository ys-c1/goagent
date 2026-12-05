#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""模型实验：A=原句条件，B=强制拆句条件，每篇各问一次。

判定全部走确定性的表层规则（不调用模型做裁判），人工复核在 review.py 单独做：
  exception_kept: 答案同时出现金标例外项，且其邻近窗口内出现否定/排除线索
  main_kept:      答案保留金标肯定主干的核心内容（scope 词 + 谓语关键实词）
  lost:           例外丢失 = not exception_kept
另记录答案长度（字符数 / 粗估 token）。
"""
import json
import os
import re
import sys
import threading
import urllib.request
import urllib.error
from concurrent.futures import ThreadPoolExecutor

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rules  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
RAW_PATH = os.path.join(HERE, "results", "raw_runs.json")

BASE_URL = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
AUTH = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = os.environ.get("EXP_MODEL", "auto_model/urm")

PROMPT_TMPL = (
    "你是技术文档问答助手。只能依据下面文档回答，不要补充文档之外的信息，"
    "不要臆测；若文档对范围有限定或例外，必须在答案中明确写出。\n\n"
    "文档：\n{doc}\n\n问题：{q}\n\n请用一到三句中文直接回答。"
)

# 各主题肯定谓语里的关键实词，用于判定主干是否被保留
MAIN_KEYWORD = {
    "browser": "WebSocket",
    "api": "签名头",
    "region": "落盘加密",
    "account": "双因素认证",
    "retry": "自动重试",
}


def call_model(doc_text: str, question: str) -> str:
    payload = {
        "model": MODEL,
        "max_tokens": 2048,
        "temperature": 0,
        "messages": [{"role": "user",
                      "content": PROMPT_TMPL.format(doc=doc_text, q=question)}],
    }
    data = json.dumps(payload).encode("utf-8")
    headers = {
        "x-api-key": AUTH,
        "authorization": "Bearer " + AUTH,
        "anthropic-version": "2023-06-01",
        "content-type": "application/json",
    }
    last_err = None
    for attempt in range(5):
        try:
            req = urllib.request.Request(BASE_URL + "/v1/messages", data=data, headers=headers)
            with urllib.request.urlopen(req, timeout=120) as r:
                obj = json.loads(r.read().decode("utf-8"))
            texts = [b.get("text", "") for b in obj.get("content", []) if b.get("type") == "text"]
            out = "".join(texts).strip()
            if out:
                return out
            last_err = "empty text block: " + json.dumps(obj)[:200]
        except (urllib.error.URLError, urllib.error.HTTPError, TimeoutError) as e:
            last_err = repr(e)
        except json.JSONDecodeError as e:
            last_err = repr(e)
    raise RuntimeError("model call failed after retries: " + str(last_err))


def estimate_tokens(s: str) -> int:
    # 粗估：中文按字、ASCII 词按词，与仓库 chunk.EstimateTokens 同量级
    cjk = len(re.findall(r"[一-鿿]", s))
    ascii_words = len(re.findall(r"[A-Za-z0-9]+", s))
    return cjk + ascii_words


def _norm(s: str) -> str:
    # 归一化：去全部空白，避免“旧版 IE”vs“旧版IE”这类书写差异误判
    return re.sub(r"\s+", "", s)


# 类名/泛词：模型常把“旧版 IE 浏览器”简称为“旧版 IE”，匹配时可回退到去掉类名的核心
_GENERIC_TAILS = ("浏览器", "接口", "区域", "账号", "子账号", "请求")
_GENERIC_HEADS = ("所有", "全部")


def _item_cores(item: str) -> list:
    """金标例外项 -> 候选核心串，按特异性从强到弱排列。"""
    n = _norm(item)
    cores = [n]
    stripped = n
    for tail in _GENERIC_TAILS:
        if stripped.endswith(tail) and len(stripped) > len(tail):
            stripped = stripped[: -len(tail)]
    for head in _GENERIC_HEADS:
        if stripped.startswith(head) and len(stripped) > len(head):
            stripped = stripped[len(head):]
    if stripped and stripped != n and len(stripped) >= 3:
        cores.append(stripped)
    return cores


def judge(answer: str, doc: dict) -> dict:
    gold = doc["gold"]
    norm_ans = _norm(answer)
    idx, matched_core = -1, None
    for core in _item_cores(gold["exception_item"]):
        idx = norm_ans.find(core)
        if idx >= 0:
            matched_core = core
            break
    if idx >= 0:
        window = norm_ans[max(0, idx - 12): idx + len(matched_core) + 12]
        neg_near = any(cue in window for cue in rules.NEG_CUES)
    else:
        neg_near = False
    exception_kept = idx >= 0 and neg_near
    scope_ok = _norm(gold["scope"][:2]) in norm_ans  # 如“所有浏览器”取“所有浏览”宽松匹配
    kw = MAIN_KEYWORD[doc["domain"]]
    main_kept = scope_ok and _norm(kw) in norm_ans
    return {
        "exception_kept": exception_kept,
        "main_kept": main_kept,
        "lost": not exception_kept,
        "item_mentioned": idx >= 0,
        "neg_cue_near_item": neg_near,
        "chars": len(answer),
        "tokens_est": estimate_tokens(answer),
    }


def load_cache() -> dict:
    if os.path.exists(RAW_PATH):
        return json.load(open(RAW_PATH, encoding="utf-8"))
    return {}


def save_cache(cache: dict) -> None:
    tmp = RAW_PATH + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(cache, f, ensure_ascii=False, indent=1)
    os.replace(tmp, RAW_PATH)


def main() -> None:
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    cache = load_cache()
    lock = threading.Lock()
    todo = []
    for d in docs:
        sp = rules.split_document(d)
        jobs = [
            (d["doc_id"], "A_orig", d["text"]),
            (d["doc_id"], "B_split", sp["split_text"]),
        ]
        for key, cond, text in jobs:
            cache_key = f"{key}|{cond}"
            if cache_key not in cache:
                todo.append((d, cache_key, cond, text))
    print(f"total={len(docs) * 2} cached={len(docs) * 2 - len(todo)} todo={len(todo)}")

    def worker(job):
        d, cache_key, cond, text = job
        try:
            ans = call_model(text, d["question"])
        except Exception as e:  # 容错：单条失败不拖垮整轮，留给串行补跑
            print("  FAIL", cache_key, repr(e)[:120])
            return None
        rec = {
            "doc_id": d["doc_id"], "pattern": d["pattern"], "domain": d["domain"],
            "depth": d["depth"], "condition": cond, "question": d["question"],
            "doc_text": text, "answer": ans,
        }
        rec.update(judge(ans, d))
        with lock:
            cache[cache_key] = rec
            if len(cache) % 20 == 0:
                save_cache(cache)
                print(f"  progress {len(cache)}/{len(docs) * 2}")
        return cache_key

    with ThreadPoolExecutor(max_workers=4) as ex:
        list(ex.map(worker, todo))
    save_cache(cache)

    # 串行补跑并行阶段失败的任务，最多两轮
    for round_no in (1, 2):
        pending = [j for j in todo if j[1] not in cache]
        if not pending:
            break
        print(f"补跑第 {round_no} 轮：{len(pending)} 条")
        for job in pending:
            key = worker(job)
            if key:
                save_cache(cache)
    failed = [j[1] for j in todo if j[1] not in cache]
    if failed:
        raise RuntimeError(f"{len(failed)} 条始终失败: {failed[:5]}")
    recs = sorted(cache.values(), key=lambda r: (r["doc_id"], r["condition"]))
    a = [r for r in recs if r["condition"] == "A_orig"]
    b = [r for r in recs if r["condition"] == "B_split"]
    print(f"done. A 丢失 {sum(r['lost'] for r in a)}/{len(a)}，"
          f"B 丢失 {sum(r['lost'] for r in b)}/{len(b)}")


if __name__ == "__main__":
    main()
