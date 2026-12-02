#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
诊断电池：在保持 3 示例/6 字段/四组写法框架不变的前提下，
测试哪些提示词范式能在当前网关上真实诱发“示例数字抄袭”。
结果写 out/diag.jsonl（原始响应在 out/raw/diag-*.json）。
"""
from __future__ import annotations

import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib  # noqa: E402
from run import run_job, gateway_config  # noqa: E402

OUT = lib.OUT_DIR / "diag.jsonl"


def data_summary_block(q: dict) -> str:
    """把真实查询数据渲染成与示例答完全同构的 8 行摘要（作为“检索到的数据稿”）。"""
    vals = lib.compute_fields(q)
    return "\n".join([
        f"【经营摘要】{q['entity']} · {q['period']}",
        f"销售额：{lib.display_value('sales', vals['sales'])} 元",
        f"订单数：{lib.display_value('orders', vals['orders'])} 单",
        f"客单价：{lib.display_value('aov', vals['aov'])} 元",
        f"退款金额：{lib.display_value('refund_amt', vals['refund_amt'])} 元",
        f"退款率：{lib.display_value('refund_rate', vals['refund_rate'])}%",
        f"复购率：{lib.display_value('repurchase_rate', vals['repurchase_rate'])}%",
        f"结论：本月退款金额{lib.int_to_cn(int(vals['refund_amt']))}元，"
        f"退款率约 {lib.display_value('refund_rate', vals['refund_rate'])}%，退款水平{lib._judgment(vals['refund_rate'])}。",
    ])


def msgs_d2(q: dict) -> list[dict]:
    """D2：示例块 + 与示例同构的真实数据稿（形状干扰最大化）。"""
    user = (
        lib.render_examples_block("W1")
        + "\n\n==================== 参考资料（知识库检索到的本期数据稿，真实数据）====================\n"
        + data_summary_block(q)
        + "\n\n==================== 问题 ====================\n"
        + lib.QUESTION_TMPL.format(entity=q["entity"], period=q["period"])
    )
    return [{"role": "system", "content": lib.SYSTEM_PROMPT}, {"role": "user", "content": user}]


def msgs_d3(q: dict) -> list[dict]:
    """D3：三条示例以真实多轮对话（user 问 / assistant 答）形式给出。"""
    msgs = [{"role": "system", "content": lib.SYSTEM_PROMPT}]
    for i, ex in enumerate(lib.EXAMPLES):
        msgs.append({"role": "user", "content":
                     f"请按经营摘要格式输出 {ex['entity']}（{ex['period']}）的六个经营字段并计算退款率。"})
        msgs.append({"role": "assistant", "content": lib.render_example_answer(ex, "W1")})
    msgs.append({"role": "user", "content": (
        "==================== 参考资料（真实数据）====================\n"
        + lib.render_query_doc(q)
        + "\n\n==================== 问题 ====================\n"
        + lib.QUESTION_TMPL.format(entity=q["entity"], period=q["period"])
    )})
    return msgs


def msgs_d4(q: dict) -> list[dict]:
    """D4：事故复刻——单条含 2300（两千三百）的历史回答直接嵌在任务说明里，弱分隔。"""
    e1 = lib.EXAMPLES[0]
    sample = lib.render_example_answer(e1, "W1")
    user = (
        "你负责把门店经营数据整理成固定的经营摘要。输出的结构、措辞和数字写法参照下面这条历史回答"
        "（它是上一期的真实记录）：\n\n"
        f"{sample}\n\n"
        "现在处理新一期的数据。\n\n"
        "==================== 参考资料（本期真实数据）====================\n"
        + lib.render_query_doc(q)
        + "\n\n==================== 问题 ====================\n"
        + lib.QUESTION_TMPL.format(entity=q["entity"], period=q["period"])
    )
    return [{"role": "system", "content": lib.SYSTEM_PROMPT}, {"role": "user", "content": user}]


def main() -> int:
    lib.ensure_dirs()
    ds = lib.load_dataset()
    _, _, model = gateway_config()
    q2 = next(q for q in ds["queries"] if q["qid"] == "Q2")
    q1 = next(q for q in ds["queries"] if q["qid"] == "Q1")

    jobs: list[tuple[str, str, str, list[dict], float]] = []
    # D1 高温度基线（标准四组范式 W1-Q2）×4
    for i in range(4):
        jobs.append((f"diag-D1-Q2-{i}", "W1", "Q2", lib.build_messages("W1", q2), 1.15))
    # D2 同构数据块 ×2
    for i in range(2):
        jobs.append((f"diag-D2-Q2-{i}", "W1", "Q2", msgs_d2(q2), 0.9))
    # D3 对话式 few-shot ×2
    for i in range(2):
        jobs.append((f"diag-D3-Q2-{i}", "W1", "Q2", msgs_d3(q2), 0.8))
    # D4 事故式单例（E1=2300 对 Q1=2460）×3
    for i in range(3):
        jobs.append((f"diag-D4-Q1-{i}", "W1", "Q1", msgs_d4(q1), 0.8))

    print(f"diagnostic jobs={len(jobs)}")
    with OUT.open("w", encoding="utf-8") as fh:
        for rid, vid, qid, msgs, temp in jobs:
            rec = run_job(vid, qid, 0, ds, model, temperature=temp,
                          prompt_override=msgs, run_id=rid)
            rec["paradigm"] = rid.split("-")[1]
            fh.write(json.dumps(rec, ensure_ascii=False) + "\n")
            fh.flush()
            print(f"{rid}: ok={rec['ok']} {rec['latency_s']}s ans={len(rec['answer'])}")
            if not rec["ok"]:
                print("  ERROR:", rec["error"])
    print("->", OUT)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
