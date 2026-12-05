#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成 60 篇含例外结构的技术文档语料。

结构：4 种例外句式 × 5 个主题域 × 3 层从句深度 = 60 篇。
每篇含 1 个目标句（带结构化金标：肯定主干、例外项、例外标记、深度）+ 2 句中性填充。
全部句子由手工模板 + 领域词表确定性生成，金标由生成过程直接给出，不依赖事后猜测。
"""
import json
import os

HERE = os.path.dirname(os.path.abspath(__file__))

PATTERNS = {
    "P1_chule": "除了…以外（介词短语型例外）",
    "P2_chuwai": "…除外（后置排除型例外）",
    "P3_jin": "仅…不…（限定反差型例外）",
    "P4_chufei": "除非…否则…（条件豁免型例外）",
}

# 每个主题域：scope 全称对象、subset 被排除的子集、affirm 肯定谓语/属性、filler 中性句
DOMAINS = {
    "browser": {
        "scope": "所有浏览器",
        "subset": "旧版 IE 浏览器",
        "subset_short": "旧版 IE",
        "affirm": "都支持 WebSocket 长连接",
        "neg_affirm": "不支持 WebSocket 长连接",
        "q": "该特性的浏览器支持范围是什么",
        "fillers": [
            "页面静态资源默认走 CDN 边缘节点分发。",
            "前端构建产物会按浏览器列表自动注入 polyfill。",
        ],
    },
    "api": {
        "scope": "所有开放接口",
        "subset": "批量导出接口",
        "subset_short": "批量导出接口",
        "affirm": "都要求携带签名头",
        "neg_affirm": "不要求携带签名头",
        "q": "接口鉴权策略的适用范围是什么",
        "fillers": [
            "签名头采用 HMAC-SHA256 计算，时间戳有效期为五分钟。",
            "网关会对未通过鉴权的请求返回 401 状态码。",
        ],
    },
    "region": {
        "scope": "所有部署区域",
        "subset": "海外区域",
        "subset_short": "海外区域",
        "affirm": "都默认开启数据落盘加密",
        "neg_affirm": "默认不开启数据落盘加密",
        "q": "落盘加密策略的适用范围是什么",
        "fillers": [
            "落盘加密使用 AES-256 算法，密钥由 KMS 统一托管。",
            "区域配置变更通过工单审批后由运维平台下发。",
        ],
    },
    "account": {
        "scope": "所有账号类型",
        "subset": "只读子账号",
        "subset_short": "只读子账号",
        "affirm": "都需要开启双因素认证",
        "neg_affirm": "不需要开启双因素认证",
        "q": "双因素认证策略的适用范围是什么",
        "fillers": [
            "双因素认证支持动态令牌与硬件密钥两种方式。",
            "账号安全事件会写入审计日志并保留一百八十天。",
        ],
    },
    "retry": {
        "scope": "所有失败请求",
        "subset": "幂等性未知的写请求",
        "subset_short": "幂等性未知的写请求",
        "affirm": "都由客户端自动重试",
        "neg_affirm": "不会被自动重试",
        "q": "自动重试策略的适用范围是什么",
        "fillers": [
            "重试采用指数退避，初始间隔为两百毫秒。",
            "超过最大重试次数后请求进入死信队列等待人工处理。",
        ],
    },
}

# 每加深一层，嵌套一个承载从句；depth1 为单层。
NEST = [
    # (外层前缀, 外层后缀)  —— 把目标句包进一层名词性/状语从句
    ("官方文档指出，", "，并建议接入方在上线前完成核对。"),
    ("在合规审计确认的前提下，架构组在评审记录里注明，", "，该结论已同步至运维知识库。"),
]


def build_sentence(pattern: str, depth: int, d: dict) -> dict:
    """返回 {sentence, main(肯定主干), exception(例外项), marker}。"""
    s, x, a, na = d["scope"], d["subset"], d["affirm"], d["neg_affirm"]
    if pattern == "P1_chule":
        sentence = f"除了{x}以外，{s}{a}。"
        marker = "除了…以外"
    elif pattern == "P2_chuwai":
        sentence = f"{s}{a}，{x}除外。"
        marker = "…除外"
    elif pattern == "P3_jin":
        sentence = f"{s}{a}，仅{x}{na}。"
        marker = "仅…不…"
    else:  # P4_chufei
        sentence = f"除非是{x}，否则{s}{a}。"
        marker = "除非…否则…"

    main = f"{s}{a}。"
    exception = f"{x}{na}。" if pattern in ("P3_jin", "P4_chufei") else f"{x}不适用“{a.rstrip('。')}”。"

    # 从句深度：depth>1 时逐层包裹，深度按承载从句的嵌套层数计
    for layer in range(depth - 1):
        pre, suf = NEST[layer]
        sentence = pre + sentence.rstrip("。") + suf
    return {"sentence": sentence, "main": main, "exception": exception, "marker": marker}


def main() -> None:
    docs = []
    for pkey, pname in PATTERNS.items():
        for dkey, d in DOMAINS.items():
            for depth in (1, 2, 3):
                built = build_sentence(pkey, depth, d)
                doc_id = f"{pkey}__{dkey}__d{depth}"
                text = d["fillers"][0] + built["sentence"] + d["fillers"][1]
                docs.append({
                    "doc_id": doc_id,
                    "pattern": pkey,
                    "pattern_name": pname,
                    "domain": dkey,
                    "depth": depth,
                    "text": text,
                    "target_sentence": built["sentence"],
                    "gold": {
                        "scope": d["scope"],
                        "main_claim": built["main"],
                        "exception_item": d["subset"],
                        "exception_claim": built["exception"],
                        "marker": built["marker"],
                    },
                    "question": d["q"] + "？",
                })
    assert len(docs) == 60, len(docs)
    out = os.path.join(HERE, "data", "corpus.json")
    with open(out, "w", encoding="utf-8") as f:
        json.dump(docs, f, ensure_ascii=False, indent=1)
    print(f"wrote {len(docs)} docs -> {out}")
    for p in PATTERNS:
        ex = next(x for x in docs if x["pattern"] == p and x["depth"] == 3)
        print(f"\n[{p}] depth3 示例：\n  {ex['target_sentence']}")
        print(f"  问：{ex['question']}\n  金标例外：{ex['gold']['exception_claim']}")


if __name__ == "__main__":
    main()
