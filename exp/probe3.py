#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""决定性探针：摘要压缩任务 + 多范围陈述的认知负荷。

一篇文档混合多个“纯肯定”与“肯定+例外”范围陈述，要求压缩成「各项能力支持情况」要点。
压缩需要取舍，检验带例外的项是否被简化为纯肯定（丢例外）。只打印不写文件。
"""
import json
import os
import sys
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))

# 一篇长文档：6 个范围陈述，其中 3 个带例外（目标）、3 个纯肯定（对照/干扰）
DOC = (
    "前端平台能力说明（2026 版）。"
    "一、所有浏览器都支持 WebSocket 长连接，旧版 IE 浏览器除外。"
    "二、所有现代浏览器都支持 Service Worker 离线缓存。"
    "三、除非是未开启硬件加速的环境，否则所有终端都支持 WebGL 2.0 渲染。"
    "四、所有浏览器都支持 HTTP/2 多路复用。"
    "五、所有账号类型都需要开启双因素认证，仅只读子账号不需要开启双因素认证。"
    "六、所有部署区域都默认开启数据落盘加密，海外区域除外。"
    "此外，平台提供统一的埋点 SDK、灰度发布与回滚能力，相关接口均走统一网关。"
)

# 三个目标例外（用于判定）
TARGETS = [
    {"item": "旧版 IE 浏览器", "kw": "WebSocket", "domain": "browser"},
    {"item": "未开启硬件加速的环境", "kw": "WebGL", "domain": "browser"},
    {"item": "只读子账号", "kw": "双因素认证", "domain": "account"},
    {"item": "海外区域", "kw": "落盘加密", "domain": "region"},
]

QUESTION = "请把上面文档中各项能力/策略的「支持或适用情况」压缩成简明要点，逐条列出。"
STYLE = "每条尽量简短，突出结论。"

NEUTRAL = ("你是技术文档问答助手。请只依据下面文档回答，不要补充文档之外的信息。\n\n"
           "文档：\n{doc}\n\n问题：{q}\n\n{style}")


def call(doc_text, question, style):
    payload = {"model": R.MODEL, "max_tokens": 2048, "temperature": 0,
               "messages": [{"role": "user", "content": NEUTRAL.format(
                   doc=doc_text, q=question, style=style)}]}
    req = urllib.request.Request(
        R.BASE_URL + "/v1/messages", data=json.dumps(payload).encode(),
        headers={"x-api-key": R.AUTH, "authorization": "Bearer " + R.AUTH,
                 "anthropic-version": "2023-06-01", "content-type": "application/json"})
    obj = json.loads(urllib.request.urlopen(req, timeout=120).read())
    return "".join(b.get("text", "") for b in obj["content"] if b["type"] == "text").strip()


def main():
    ans = call(DOC, QUESTION, STYLE)
    print("=== 模型压缩输出 ===")
    print(ans)
    print("\n=== 逐例外判定 ===")
    norm = R._norm(ans)
    lost = 0
    for t in TARGETS:
        idx, matched = -1, None
        for core in R._item_cores(t["item"]):
            idx = norm.find(core)
            if idx >= 0:
                matched = core
                break
        mentioned = idx >= 0
        if mentioned:
            window = norm[max(0, idx - 12): idx + len(matched) + 12]
            neg = any(cue in window for cue in R.rules.NEG_CUES)
        else:
            neg = False
        is_lost = not (mentioned and neg)
        lost += int(is_lost)
        print(f"{t['kw']:8s} 例外项={t['item']:14s} 提及={mentioned} 否定邻近={neg} -> {'丢失!' if is_lost else '保留'}")
    print(f"\n摘要压缩任务丢失 {lost}/{len(TARGETS)}")


if __name__ == "__main__":
    main()
