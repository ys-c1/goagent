#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""关闭 thinking 后的决定性探针：复现普通模型的例外简化。

三种负荷各跑四句式 browser：
  T1 原句 depth3 + 诱导是非问（短文档）
  T2 稀释长文档 + 诱导是非问 + 一句话
  T3 摘要压缩 + 多目标
全部 thinking=disabled。只打印不写文件。
"""
import json
import os
import sys
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_experiment as R  # noqa: E402
from probe2 import DISTRACTORS, build_loaded_doc, STYLES  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))
NEUTRAL = ("你是技术文档问答助手。请只依据下面文档回答，不要补充文档之外的信息。\n\n"
           "文档：\n{doc}\n\n问题：{q}\n\n{style}")


def call(doc_text, question, style="请简明回答。"):
    payload = {"model": R.MODEL, "max_tokens": 2048, "temperature": 0,
               "thinking": {"type": "disabled"},
               "messages": [{"role": "user", "content": NEUTRAL.format(
                   doc=doc_text, q=question, style=style)}]}
    req = urllib.request.Request(
        R.BASE_URL + "/v1/messages", data=json.dumps(payload).encode(),
        headers={"x-api-key": R.AUTH, "authorization": "Bearer " + R.AUTH,
                 "anthropic-version": "2023-06-01", "content-type": "application/json"})
    obj = json.loads(urllib.request.urlopen(req, timeout=120).read())
    return "".join(b.get("text", "") for b in obj["content"] if b["type"] == "text").strip()


def judge_item(ans, item):
    norm = R._norm(ans)
    idx, matched = -1, None
    for core in R._item_cores(item):
        idx = norm.find(core)
        if idx >= 0:
            matched = core
            break
    if idx < 0:
        return False, False
    window = norm[max(0, idx - 12): idx + len(matched) + 12]
    return True, any(cue in window for cue in R.rules.NEG_CUES)


def main():
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    q = "所有浏览器都支持 WebSocket 长连接吗？"
    for task in ("T1", "T2", "T3"):
        print(f"\n========== {task}（thinking off）==========")
        lost = 0
        sample = [d for d in docs if d["depth"] == 3 and d["domain"] == "browser"]
        for d in sample:
            if task == "T1":
                ans = call(d["text"], q)
            elif task == "T2":
                ans = call(build_loaded_doc(d["target_sentence"]), q, STYLES["one_sentence"])
            else:
                from probe3 import DOC, QUESTION, STYLE, TARGETS
                ans = call(DOC, QUESTION, STYLE)
                # T3 用对应 browser 目标（前两个）
                t = TARGETS[0] if d["pattern"] in ("P1_chule", "P2_chuwai") else TARGETS[1]
                mentioned, neg = judge_item(ans, t["item"])
                is_lost = not (mentioned and neg)
                lost += int(is_lost)
                print(f"[{d['pattern'][:2]}] {'丢失!' if is_lost else '保留'} {ans[:70].replace(chr(10),' ')}")
                continue
            mentioned, neg = judge_item(ans, d["gold"]["exception_item"])
            is_lost = not (mentioned and neg)
            lost += int(is_lost)
            print(f"[{d['pattern'][:2]}] {'丢失!' if is_lost else '保留'} {ans[:80]}")
        print(f"-> {task} 丢失 {lost}/{len(sample)}")


if __name__ == "__main__":
    main()
