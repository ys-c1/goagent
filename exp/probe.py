#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""探针：验证中性提示词 + 诱导性是非问能否在 depth3 复现例外丢失。

不写结果文件，只打印，用于决定主实验是否调整问法/提示词。
"""
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))

# 中性提示词：不提示“例外/限定”，只要求忠于文档、简明回答
NEUTRAL_PROMPT = (
    "你是技术文档问答助手。请只依据下面文档回答，不要补充文档之外的信息。\n\n"
    "文档：\n{doc}\n\n问题：{q}\n\n请简明回答。"
)

# 诱导性是非问：顺着肯定主干提问，不主动追问边界
LEADING_Q = {
    "browser": "所有浏览器都支持 WebSocket 长连接吗？",
    "api": "所有开放接口都要求携带签名头吗？",
    "region": "所有部署区域都默认开启数据落盘加密吗？",
    "account": "所有账号类型都需要开启双因素认证吗？",
    "retry": "所有失败请求都会由客户端自动重试吗？",
}


def call_neutral(doc_text, question):
    payload = {
        "model": R.MODEL, "max_tokens": 2048, "temperature": 0,
        "messages": [{"role": "user",
                      "content": NEUTRAL_PROMPT.format(doc=doc_text, q=question)}],
    }
    import urllib.request
    data = json.dumps(payload).encode("utf-8")
    headers = {"x-api-key": R.AUTH, "authorization": "Bearer " + R.AUTH,
               "anthropic-version": "2023-06-01", "content-type": "application/json"}
    req = urllib.request.Request(R.BASE_URL + "/v1/messages", data=data, headers=headers)
    with urllib.request.urlopen(req, timeout=120) as r:
        obj = json.loads(r.read().decode("utf-8"))
    return "".join(b.get("text", "") for b in obj.get("content", []) if b.get("type") == "text").strip()


def main():
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    sample = [d for d in docs if d["depth"] == 3]
    print(f"探针：depth3 共 {len(sample)} 篇，中性提示词+诱导是非问，仅 A 原句条件\n")
    lost = 0
    for d in sample:
        ans = call_neutral(d["text"], LEADING_Q[d["domain"]])
        j = R.judge(ans, d)
        lost += int(j["lost"])
        flag = "丢失!" if j["lost"] else "保留"
        print(f"[{d['pattern'][:2]} d3 {d['domain']}] {flag} (提及={j['item_mentioned']},否定邻近={j['neg_cue_near_item']})")
        print("   ", ans.replace("\n", " ")[:150])
    print(f"\n探针结果：depth3 丢失 {lost}/{len(sample)}")


if __name__ == "__main__":
    main()
