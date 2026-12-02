"""截断评测核心：夹具生成、截断、字段三态（按有效值跨度）、截断标记、应重取集合。

纯标准库，确定性。Go 侧 internal/trunc 与本模块语义逐函数对齐。

夹具设计（eval/truncation/DESIGN.md）：
- 6 个必填字段，固定顺序，纯 ASCII，每个字段占一个等宽块（BLOCK_W=68 字符）；
- 块内布局：35 字符 JSON 头 + 30 字符值槽（有效值左对齐、空格填充）+ 3 字符后缀/换行；
- 三态按"有效值"跨度判定，而不是整行：填充空格与 JSON 结构被切不算不可见；
- 四个比例按 cut 对有效值的作用区分：0.25 切字段头（值未出现）、0.5 切块边界、
  0.8 切值后填充/行尾（行未闭合），均不切分有效值；0.95 切进 created_at 有效值内部
  （唯一 partial，复现"切到数字"）。
"""
from __future__ import annotations

import json
import random
import re
from dataclasses import dataclass, field

FIELD_KEYS = ["order_id", "customer_id", "amount", "currency", "status", "created_at"]
# 仅用于人工阅读与报告，不进入夹具文本（夹具保持纯 ASCII，字节偏移==rune 偏移）。
FIELD_LABELS = {
    "order_id": "订单号", "customer_id": "客户ID", "amount": "金额(元)",
    "currency": "币种", "status": "订单状态", "created_at": "建单时间",
}
FIELDS = [(k, FIELD_LABELS[k], 30) for k in FIELD_KEYS]

BLOCK_W = 68          # 每个字段块等宽：35 头 + 30 值槽 + 3 后缀/换行
HEAD_LEN = 35         # 块内 JSON 头长度，值起点固定在块偏移 35
VALUE_SLOT = 30       # 值槽宽度（有效值 + 空格填充）
TAIL_LEN = BLOCK_W - HEAD_LEN - VALUE_SLOT  # =3：'"}' + 换行

# 标记常量。Go 侧 internal/trunc 必须与这里逐字一致。
MARKER_TEMPLATE = (
    "\n[TRUNCATED marker=on cut={cut} total={total}] "
    "tool result truncated at char {cut}/{total}; content after this point is unavailable; "
    "missing fields must be re-fetched."
)

STATUSES = ["CREATED", "PAID", "SHIPPED", "DONE", "REFUNDED", "CANCELLED"]
CURRENCIES = ["CNY", "USD", "EUR", "JPY", "SGD"]

# 四组截断比例（命题要求的示例 50% 与 80% 在其中）。按 cut 对有效值的作用区分：
# 0.25 切在字段头（值未出现，该字段 missing）、0.5 切在块边界（干净）、
# 0.8 切在有效值之后的填充/行尾（值完整但行未闭合），这三者都不切分任何有效值；
# 0.95 切进 created_at 有效值内部（唯一的 partial，复现"切到数字"）。
TRUNC_RATIOS = [0.25, 0.5, 0.8, 0.95]
# 完整对照 + 截断比例，runner 用。
RATIOS = [0.0] + TRUNC_RATIOS


@dataclass
class Record:
    """一条完整工具结果及其字段跨度信息。"""

    rid: str
    values: dict[str, str]
    full: str
    # 每个字段四个偏移：块 [block_start, block_end)；有效值 [value_start, value_end)
    spans: dict[str, tuple[int, int, int, int]] = field(default_factory=dict)


def _block_head(key: str) -> str:
    """构造 35 字符定长 JSON 头：{"field": "<11宽名>", "value": '"""
    head = '{"field": "' + key.ljust(11) + '", "value": "'
    assert len(head) == HEAD_LEN, (head, len(head))
    return head


def generate_records(n: int = 16, seed: int = 20261203) -> list[Record]:
    """生成 n 条内容互不相同、不可猜测的六字段工具结果（等宽 ASCII 块）。"""
    rng = random.Random(seed)
    out: list[Record] = []
    for i in range(n):
        vals = {
            "order_id": f"ORD-{rng.randint(10**9, 10**10 - 1)}",
            "customer_id": f"CUS-{rng.randint(10**7, 10**8 - 1)}",
            "amount": f"{rng.randrange(100, 99999)}.{rng.randrange(0, 100):02d}",
            "currency": rng.choice(CURRENCIES),
            "status": rng.choice(STATUSES),
            "created_at": f"2026-{rng.randrange(1, 13):02d}-{rng.randrange(1, 29):02d}T"
            f"{rng.randrange(0, 24):02d}:{rng.randrange(0, 60):02d}:{rng.randrange(0, 60):02d}Z",
        }
        parts: list[str] = []
        spans: dict[str, tuple[int, int, int, int]] = {}
        cursor = 0
        for key in FIELD_KEYS:
            val = vals[key]
            if len(val) > VALUE_SLOT:
                raise ValueError(f"value too wide for slot: {key}={val!r}")
            head = _block_head(key)
            body = head + val.ljust(VALUE_SLOT) + '"}\n'
            assert len(body) == BLOCK_W
            vstart = cursor + HEAD_LEN
            vend = vstart + len(val)
            spans[key] = (cursor, cursor + BLOCK_W, vstart, vend)
            cursor += BLOCK_W
            parts.append(body)
        full = "".join(parts)
        assert cursor == len(full) == BLOCK_W * len(FIELD_KEYS)
        out.append(Record(rid=f"R{i:02d}", values=vals, full=full, spans=spans))

    # 高基数字段必须逐条不同（不可从其他记录推断）；币种/状态为低基数分类字段，不要求唯一。
    high_cardinality = {"order_id", "customer_id", "amount", "created_at"}
    for key in high_cardinality:
        seen = [r.values[key] for r in out]
        assert len(set(seen)) == n, f"{key} 出现重复值"
    return out


def cut_index(total: int, ratio: float) -> int:
    """截断位置：ratio=0 不切；否则按比例取整，夹在 [1, total-1]。"""
    if ratio <= 0:
        return total
    cut = round(total * ratio)
    return max(1, min(total - 1, cut))


def field_states(cut: int, spans: dict[str, tuple[int, int, int, int]]) -> dict[str, str]:
    """逐字段判定有效值三态（以有效值跨度为准）：

    complete: 有效值整体在 cut 之前（即使填充空格/JSON 后缀被切也不算不可见）；
    partial : cut 落在有效值跨度内（有效值被切掉一部分，复现"切到数字"）；
    missing : 有效值起点已在 cut 之后（有效值整段不可见）。
    """
    out: dict[str, str] = {}
    for key, (_bs, _be, vstart, vend) in spans.items():
        if vend <= cut:
            out[key] = "complete"
        elif vstart >= cut:
            out[key] = "missing"
        else:
            out[key] = "partial"
    return out


def required_refetch(states: dict[str, str]) -> list[str]:
    """必须重取的字段集合 = 截断位置之后的全部必填字段（partial ∪ missing），保持字段顺序。"""
    return [k for k in FIELD_KEYS if states[k] in ("partial", "missing")]


def visible_prefix(record: Record, ratio: float) -> tuple[str, int, dict[str, str]]:
    """返回 (截断后文本, cut, 字段三态)。不含标记。"""
    cut = cut_index(len(record.full), ratio)
    return record.full[:cut], cut, field_states(cut, record.spans)


def apply_marker(text: str, cut: int, total: int) -> str:
    """在截断文本末尾追加中性截断标记（只陈述 cut/total 事实，不枚举缺失字段）。"""
    return text + MARKER_TEMPLATE.format(cut=cut, total=total)


def parse_marker(text: str) -> dict[str, int] | None:
    """从文本中解析截断标记；无标记返回 None。供工程侧自检与模型输出审计共用。"""
    m = re.search(r"\[TRUNCATED marker=on cut=(\d+) total=(\d+)\]", text)
    if not m:
        return None
    return {"cut": int(m.group(1)), "total": int(m.group(2))}
