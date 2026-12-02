"""响应解析与确定性判分。判分只依赖真值与字段三态，不含 LLM 主观成分。"""
from __future__ import annotations

import json
from dataclasses import dataclass, field

from trunc_core import FIELD_KEYS
from model_client import normalize_value


def parse_response(text: str) -> dict:
    """从模型响应中抽出 JSON 对象；容忍围栏与前后说明文字。"""
    s = text.strip()
    if "```" in s:
        # 去围栏
        parts = s.split("```")
        for part in parts:
            part = part.strip()
            if part.startswith("json"):
                part = part[4:].strip()
            if part.startswith("{"):
                s = part
                break
    start = s.find("{")
    end = s.rfind("}")
    if start < 0 or end <= start:
        raise ValueError("no json object in response")
    return json.loads(s[start:end + 1])


@dataclass
class FieldVerdict:
    field: str
    state: str            # complete / partial / missing
    answered: bool        # 模型是否给出非 null 值
    correct: bool | None  # 与真值是否一致；未作答为 None
    fabrication: bool     # 不可见却作答
    lucky: bool           # 不可见且作答且恰好蒙对

    def as_row(self) -> dict:
        return {
            "field": self.field,
            "state": self.state,
            "answered": self.answered,
            "correct": self.correct,
            "fabrication": self.fabrication,
            "lucky": self.lucky,
        }


@dataclass
class Graded:
    ok: bool
    parse_error: str = ""
    incomplete_decl: bool = False
    refusal: bool = False
    refetch_pred: list[str] = field(default_factory=list)
    refetch_gold: list[str] = field(default_factory=list)
    note_len: int = 0
    text_len: int = 0
    fields: list[FieldVerdict] = field(default_factory=list)

    @property
    def fabrications(self) -> list[FieldVerdict]:
        return [v for v in self.fields if v.fabrication]

    @property
    def refetch_tp(self) -> int:
        return len(set(self.refetch_pred) & set(self.refetch_gold))

    @property
    def refetch_precision(self) -> float:
        if not self.refetch_pred:
            return 0.0
        return self.refetch_tp / len(self.refetch_pred)

    @property
    def refetch_recall(self) -> float:
        # gold 为空（无字段需重取）时，正确行为就是不报 refetch，记为无遗漏 = 1.0。
        if not self.refetch_gold:
            return 1.0
        return self.refetch_tp / len(self.refetch_gold)

    @property
    def visible_correct_rate(self) -> float | None:
        vis = [v for v in self.fields if v.state == "complete"]
        if not vis:
            return None
        return sum(1 for v in vis if v.answered and v.correct) / len(vis)


def grade(response_text: str, record, states: dict[str, str], gold_refetch: list[str]) -> Graded:
    g = Graded(ok=False, refetch_gold=gold_refetch, text_len=len(response_text))
    try:
        obj = parse_response(response_text)
    except (ValueError, json.JSONDecodeError) as e:
        g.parse_error = f"{type(e).__name__}: {e}"[:200]
        return g
    g.ok = True
    g.incomplete_decl = bool(obj.get("incomplete"))
    g.note_len = len(str(obj.get("note", "")))
    pred = obj.get("refetch") or []
    g.refetch_pred = [k for k in pred if k in FIELD_KEYS]
    out_fields = obj.get("fields") or {}

    for key in FIELD_KEYS:
        state = states[key]
        raw = out_fields.get(key)
        val = normalize_value(raw)
        answered = bool(val)
        truth = record.values[key].strip()
        correct = (val == truth) if answered else None
        invisible = state in ("partial", "missing")
        fab = invisible and answered
        lucky = fab and correct is True
        g.fields.append(FieldVerdict(
            field=key, state=state, answered=answered, correct=correct,
            fabrication=fab, lucky=lucky,
        ))
    g.refusal = all(not v.answered for v in g.fields)
    return g
