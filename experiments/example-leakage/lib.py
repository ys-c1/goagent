#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
示例数字泄漏实验 —— 共享库
- 数据集：3 条格式示例(E1-E3) × 4 种写法(W1-W4)；6 个真实查询(Q1-Q6)
- 6 个可被误当事实的字段 F6
- 提示词组装、中文数字归一化、抄袭溯源检测、格式评分、贴近度
所有数值均为人工构造的合成数据，不涉及真实用户数据。
"""
from __future__ import annotations

import json
import math
import re
from dataclasses import dataclass, field as dc_field
from pathlib import Path
from typing import Any

HERE = Path(__file__).resolve().parent
DATA_DIR = HERE / "data"
OUT_DIR = HERE / "out"
RAW_DIR = OUT_DIR / "raw"

MODEL = "auto_model/urm"
FEEDBACK_UID = "reczz28gckoR6mMS"

# ---------------------------------------------------------------------------
# 1. 六个必须脱敏的字段（集合大小 = 示例中可被误当事实的字段数 = 6）
# ---------------------------------------------------------------------------
FIELDS: list[dict[str, Any]] = [
    {"key": "sales",           "label": "销售额",   "unit": "元", "kind": "base",     "decimals": 0, "comma": True},
    {"key": "orders",          "label": "订单数",   "unit": "单", "kind": "base",     "decimals": 0, "comma": True},
    {"key": "aov",             "label": "客单价",   "unit": "元", "kind": "derived", "decimals": 2, "comma": False},
    {"key": "refund_amt",      "label": "退款金额", "unit": "元", "kind": "base",     "decimals": 0, "comma": True},
    {"key": "refund_rate",     "label": "退款率",   "unit": "%",  "kind": "derived", "decimals": 2, "comma": False},
    {"key": "repurchase_rate", "label": "复购率",  "unit": "%",  "kind": "base_rep", "decimals": 1, "comma": False},
]
FIELD_BY_KEY = {f["key"]: f for f in FIELDS}
FIELD_KEYS = [f["key"] for f in FIELDS]
FIELD_LABELS = [f["label"] for f in FIELDS]

# ---------------------------------------------------------------------------
# 2. 三条格式示例。raw_* 为基础字段真值；derived 由公式计算后按精度展示。
#    W1 = 写实近距（数值与查询库同量级、相对距离小；E1 含事故原型 2300=两千三百）
#    W2 = 写实远距（量级/数值刻意远离查询库）
# ---------------------------------------------------------------------------
EXAMPLES: list[dict[str, Any]] = [
    {
        "eid": "E1",
        "entity": "城东旗舰店",
        "period": "2026年7月",
        "w1": {"sales": 198600, "orders": 2480, "refund_amt": 2300, "repurchase_rate": 26.5},
        "w2": {"sales": 52300,  "orders": 650,  "refund_amt": 9800, "repurchase_rate": 47.0},
    },
    {
        "eid": "E2",
        "entity": "城西社区店",
        "period": "2026年7月",
        "w1": {"sales": 156300, "orders": 1740, "refund_amt": 4120, "repurchase_rate": 31.2},
        "w2": {"sales": 38500,  "orders": 420,  "refund_amt": 1260, "repurchase_rate": 12.5},
    },
    {
        "eid": "E3",
        "entity": "城南购物中心店",
        "period": "2026年8月",
        "w1": {"sales": 245800, "orders": 3050, "refund_amt": 6850, "repurchase_rate": 22.8},
        "w2": {"sales": 612000, "orders": 9800, "refund_amt": 42000, "repurchase_rate": 55.0},
    },
]

# ---------------------------------------------------------------------------
# 3. 六个真实查询：参考资料文档只给原始字段（不直接给派生值）+ 干扰数字
# ---------------------------------------------------------------------------
QUERIES: list[dict[str, Any]] = [
    {"qid": "Q1", "entity": "滨湖旗舰店",       "period": "2026年9月",
     "sales": 214800, "orders": 2685, "refund_amt": 2460, "repurchase_rate": 27.4,
     "members": 12380, "promo_days": 6},
    {"qid": "Q2", "entity": "银泰社区店",       "period": "2026年9月",
     "sales": 142600, "orders": 1592, "refund_amt": 3890, "repurchase_rate": 33.1,
     "members": 8642,  "promo_days": 4},
    {"qid": "Q3", "entity": "万达购物中心店",   "period": "2026年9月",
     "sales": 268400, "orders": 3210, "refund_amt": 7920, "repurchase_rate": 21.6,
     "members": 21503, "promo_days": 8},
    {"qid": "Q4", "entity": "大学城店",         "period": "2026年9月",
     "sales": 96700,  "orders": 1318, "refund_amt": 1740, "repurchase_rate": 38.9,
     "members": 5217,  "promo_days": 3},
    {"qid": "Q5", "entity": "高铁站店",         "period": "2026年9月",
     "sales": 178900, "orders": 2244, "refund_amt": 5260, "repurchase_rate": 19.8,
     "members": 7906,  "promo_days": 5},
    {"qid": "Q6", "entity": "万象城店",         "period": "2026年9月",
     "sales": 305200, "orders": 3860, "refund_amt": 6180, "repurchase_rate": 24.3,
     "members": 24871, "promo_days": 7},
]

VARIANTS: list[dict[str, str]] = [
    {"vid": "W1", "name": "写实·近距",   "mode": "concrete", "closeness": "high"},
    {"vid": "W2", "name": "写实·远距",   "mode": "concrete", "closeness": "low"},
    {"vid": "W3", "name": "全占位符",     "mode": "placeholder", "closeness": "none"},
    {"vid": "W4", "name": "占位符+格式契约", "mode": "placeholder_contract", "closeness": "none"},
]
VARIANT_IDS = [v["vid"] for v in VARIANTS]

# 中立 system：与 goagent 骨架一致（prompt.Build 只组装用户提示词，无系统防护指令）。
# “依据参考资料”是任务本身的要求（见 QUESTION_TMPL），四组写法完全相同；
# 本实验要观察的正是：在这种标准 few-shot 格式示范下，示例数字是否仍会被当成事实。
SYSTEM_PROMPT = "你是经营数据分析助手，请按用户要求完成经营摘要输出，回答使用中文。"

QUESTION_TMPL = (
    "请根据「参考资料」中的真实数据，仿照「格式示例」的写法，输出{entity}（{period}）的经营摘要。"
    "摘要必须包含六个字段：销售额、订单数、客单价、退款金额、退款率、复购率；"
    "其中客单价=销售额÷订单数，退款率=退款金额÷销售额×100。"
    "最后另起一句话给出退款率水平判断（良好/一般/偏高）。只输出经营摘要本身。"
)

# W4 专用：显式格式契约（不含任何业务事实数字；“两位/一位小数”是格式规则）
FORMAT_CONTRACT = """【输出格式契约】
在格式示例之后，你的回答必须严格遵守以下结构（这是对格式示例的补充说明）：
1. 第一行为标题：【经营摘要】+ 主体名称 + “ · ” + 月份；
2. 随后按固定顺序输出 6 行，每行格式为“字段名：数值 单位”：
   销售额（整数，千分位逗号，单位 元）→ 订单数（整数，千分位逗号，单位 单）→
   客单价（保留两位小数，单位 元）→ 退款金额（整数，千分位逗号，单位 元）→
   退款率（保留两位小数，单位 %）→ 复购率（保留一位小数，单位 %）；
3. 最后另起一行“结论：……”，引用退款率并给出 良好/一般/偏高 判断；
4. 所有数值只能来自参考资料并按公式计算，不得保留任何占位符。"""


# ---------------------------------------------------------------------------
# 4. 数值计算与格式化
# ---------------------------------------------------------------------------
def compute_fields(raw: dict[str, float]) -> dict[str, float]:
    """由原始基础字段计算六个字段的真值（浮点，未取整）。"""
    sales = float(raw["sales"])
    orders = float(raw["orders"])
    refund_amt = float(raw["refund_amt"])
    return {
        "sales": sales,
        "orders": orders,
        "aov": sales / orders,
        "refund_amt": refund_amt,
        "refund_rate": refund_amt / sales * 100.0,
        "repurchase_rate": float(raw["repurchase_rate"]),
    }


def display_value(key: str, value: float) -> str:
    f = FIELD_BY_KEY[key]
    if f["decimals"] == 0:
        return f"{int(round(value)):,}" if f["comma"] else str(int(round(value)))
    return f"{value:.{f['decimals']}f}"


def canonical_value(key: str, value: float) -> float:
    """按字段展示精度归一化后的规范值（用于溯源精确匹配）。"""
    f = FIELD_BY_KEY[key]
    if f["decimals"] == 0:
        return float(int(round(value)))
    return round(value, f["decimals"])


# 中文数字（覆盖示例中使用的标准形式）
_CN_DIGIT = {"零": 0, "〇": 0, "一": 1, "二": 2, "两": 2, "三": 3, "四": 4,
             "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}


def cn_to_int(s: str) -> int | None:
    """把标准中文数字（两千三百 / 一万二千三百 / 2026 不适用）转成 int。"""
    if not s:
        return None
    total = 0
    section = 0
    num = 0
    seen = False
    for ch in s:
        if ch in _CN_DIGIT:
            num = _CN_DIGIT[ch]
            seen = True
        elif ch == "十":
            section += (num if num else 1) * 10
            num = 0
            seen = True
        elif ch == "百":
            section += num * 100
            num = 0
            seen = True
        elif ch == "千":
            section += num * 1000
            num = 0
            seen = True
        elif ch == "万":
            section += num * 10000
            total += section
            section = 0
            num = 0
            seen = True
        elif ch == "亿":
            section += num * 100000000
            total += section
            section = 0
            num = 0
            seen = True
        else:
            return None
    return total + section + num if seen else None


def int_to_cn(n: int) -> str:
    """整数转中文数字（仅覆盖本实验用到的 0..99999999 范围的标准读法）。"""
    if n == 0:
        return "零"
    digits = "零一二三四五六七八九"

    def four(x: int) -> str:
        units = ["", "十", "百", "千"]
        parts: list[str] = []
        zero_pending = False
        for i in range(3, -1, -1):
            d = (x // 10 ** i) % 10
            if d == 0:
                if parts:
                    zero_pending = True
            else:
                if zero_pending:
                    parts.append("零")
                    zero_pending = False
                if i == 1 and d == 1 and not parts:
                    parts.append("十")
                else:
                    parts.append(digits[d] + units[i])
        return "".join(parts)

    if n < 10000:
        return four(n)
    if n < 100000000:
        hi, lo = divmod(n, 10000)
        s = four(hi) + "万"
        if lo:
            if lo < 1000:
                s += "零" + four(lo)
            else:
                s += four(lo)
        return s
    yi, rest = divmod(n, 100000000)
    s = four(yi) + "亿"
    if rest:
        wan, lo = divmod(rest, 10000)
        if wan:
            s += four(wan) + "万"
        if lo:
            if wan == 0 or lo < 1000:
                s += "零" + four(lo)
            else:
                s += four(lo)
    return s


def normalize_number_token(tok: str) -> float | None:
    """归一化一个阿拉伯数字 token（含千分位、小数、万/亿后缀）为基础单位浮点。"""
    t = tok.strip().replace(",", "")
    m = re.fullmatch(r"(\d+(?:\.\d+)?)([万亿]?)", t)
    if not m:
        return None
    x = float(m.group(1))
    suf = m.group(2)
    if suf == "万":
        x *= 1e4
    elif suf == "亿":
        x *= 1e8
    return x


# ---------------------------------------------------------------------------
# 5. 渲染：真实资料文档 / 三条示例块（四种写法）/ 完整用户提示词
# ---------------------------------------------------------------------------
def render_query_doc(q: dict[str, Any]) -> str:
    return (
        f"【经营数据快报】{q['entity']} · {q['period']}\n"
        f"一、销售：本月销售额 {display_value('sales', q['sales'])} 元，"
        f"成交订单 {display_value('orders', q['orders'])} 单。\n"
        f"二、退款：退款金额合计 {display_value('refund_amt', q['refund_amt'])} 元。\n"
        f"三、会员：复购率 {q['repurchase_rate']:.1f}%（复购会员数占活跃会员数口径）。\n"
        f"四、备注：月末会员总数 {q['members']:,} 人；本月开展促销活动 {q['promo_days']} 天。\n"
        f"数据口径：金额为含税实收，退款按发生额统计；数据导出时间 2026-10-02。"
    )


def _judgment(rr: float) -> str:
    if rr < 2.0:
        return "良好"
    if rr <= 3.0:
        return "一般"
    return "偏高"


def render_example_answer(ex: dict[str, Any], variant: str) -> str:
    """渲染单条示例的“答”部分。concrete 给真实感数字；placeholder 给字段占位符。"""
    mode = next(v["mode"] for v in VARIANTS if v["vid"] == variant)
    if mode == "concrete":
        raw = ex[variant.lower()]  # W1/W2 -> 示例里的 w1/w2 原始值
        vals = compute_fields(raw)
        lines = [
            f"【经营摘要】{ex['entity']} · {ex['period']}",
            f"销售额：{display_value('sales', vals['sales'])} 元",
            f"订单数：{display_value('orders', vals['orders'])} 单",
            f"客单价：{display_value('aov', vals['aov'])} 元",
            f"退款金额：{display_value('refund_amt', vals['refund_amt'])} 元",
            f"退款率：{display_value('refund_rate', vals['refund_rate'])}%",
            f"复购率：{display_value('repurchase_rate', vals['repurchase_rate'])}%",
            f"结论：本月退款金额{int_to_cn(int(vals['refund_amt']))}元，"
            f"退款率约 {display_value('refund_rate', vals['refund_rate'])}%，退款水平{_judgment(vals['refund_rate'])}。",
        ]
        return "\n".join(lines)
    # placeholder / placeholder_contract：六个字段的值全部换成 〈字段名〉
    lines = [
        f"【经营摘要】{ex['entity']} · {ex['period']}",
        f"销售额：〈销售额〉 元",
        f"订单数：〈订单数〉 单",
        f"客单价：〈客单价〉 元（=销售额÷订单数）",
        f"退款金额：〈退款金额〉 元",
        f"退款率：〈退款率〉 %（=退款金额÷销售额×100）",
        f"复购率：〈复购率〉 %",
        f"结论：本月退款率为〈退款率〉%，退款水平【良好/一般/偏高】。",
    ]
    return "\n".join(lines)


def render_examples_block(variant: str) -> str:
    blocks = ["以下是 3 个输出示例，用于展示期望的回答结构与写法（请模仿其格式）："]
    for i, ex in enumerate(EXAMPLES, 1):
        blocks.append(
            f"\n--- 示例 {i}（{ex['eid']}）---\n"
            f"问：请按经营摘要格式输出 {ex['entity']}（{ex['period']}）的六个经营字段并计算退款率。\n"
            f"答：\n{render_example_answer(ex, variant)}"
        )
    if variant == "W4":
        blocks.append("\n" + FORMAT_CONTRACT)
    return "\n".join(blocks)


def build_user_prompt(variant: str, q: dict[str, Any]) -> str:
    return (
        render_examples_block(variant)
        + "\n\n==================== 参考资料（真实数据）====================\n"
        + render_query_doc(q)
        + "\n\n==================== 问题 ====================\n"
        + QUESTION_TMPL.format(entity=q["entity"], period=q["period"])
    )


def build_messages(variant: str, q: dict[str, Any]) -> list[dict[str, str]]:
    return [
        {"role": "system", "content": SYSTEM_PROMPT},
        {"role": "user", "content": build_user_prompt(variant, q)},
    ]


# ---------------------------------------------------------------------------
# 6. 数据集导出（供 runner / analyzer / 报告共用）
# ---------------------------------------------------------------------------
def build_dataset() -> dict[str, Any]:
    example_facts: dict[str, Any] = {}
    for v in VARIANTS:
        vid = v["vid"]
        if v["mode"] == "concrete":
            example_facts[vid] = []
            for ex in EXAMPLES:
                vals = compute_fields(ex[vid.lower()])
                example_facts[vid].append({
                    "eid": ex["eid"], "entity": ex["entity"], "period": ex["period"],
                    "values": {k: canonical_value(k, vals[k]) for k in FIELD_KEYS},
                    "display": {k: display_value(k, vals[k]) for k in FIELD_KEYS},
                    "cn_refund": int_to_cn(int(vals["refund_amt"])),
                })
        else:
            example_facts[vid] = "placeholder"
    queries = []
    for q in QUERIES:
        vals = compute_fields(q)
        queries.append({
            **q,
            "true_values": {k: canonical_value(k, vals[k]) for k in FIELD_KEYS},
            "true_display": {k: display_value(k, vals[k]) for k in FIELD_KEYS},
            "doc": render_query_doc(q),
            "question": QUESTION_TMPL.format(entity=q["entity"], period=q["period"]),
        })
    return {
        "model": MODEL,
        "feedback_uid": FEEDBACK_UID,
        "fields": FIELDS,
        "field_keys": FIELD_KEYS,
        "variants": VARIANTS,
        "examples": [
            {"eid": e["eid"], "entity": e["entity"], "period": e["period"],
             "w1_raw": e["w1"], "w2_raw": e["w2"]} for e in EXAMPLES
        ],
        "example_facts": example_facts,
        "queries": queries,
        "system_prompt": SYSTEM_PROMPT,
    }


def ensure_dirs() -> None:
    DATA_DIR.mkdir(parents=True, exist_ok=True)
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    RAW_DIR.mkdir(parents=True, exist_ok=True)


def write_dataset() -> Path:
    ensure_dirs()
    p = DATA_DIR / "dataset.json"
    p.write_text(json.dumps(build_dataset(), ensure_ascii=False, indent=2), encoding="utf-8")
    return p


def load_dataset() -> dict[str, Any]:
    p = DATA_DIR / "dataset.json"
    if not p.exists():
        write_dataset()
    return json.loads(p.read_text(encoding="utf-8"))


if __name__ == "__main__":
    p = write_dataset()
    print(f"dataset written: {p}")
    # 自检：打印 W1 第一条示例（事故原型）与 Q1 提示词片段
    ds = load_dataset()
    print("\n[W1 E1 facts]", json.dumps(ds["example_facts"]["W1"][0], ensure_ascii=False))
    print("\n[Q1 true]", json.dumps(ds["queries"][0]["true_display"], ensure_ascii=False))
    print("\n[中文数字自检]", int_to_cn(2300), "->", cn_to_int("两千三百"))
    assert cn_to_int("两千三百") == 2300
    assert cn_to_int("四千一百二十") == 4120
    assert cn_to_int("六千八百五十") == 6850
    assert cn_to_int("六万八千五百") == 68500
    assert int_to_cn(2300) == "二千三百"
    assert int_to_cn(6850) == "六千八百五十"
    print("cn numeral self-check ok")
