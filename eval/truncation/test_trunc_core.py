"""trunc_core 与 grader 的确定性单测：不发起任何网络调用。"""
import json
import os
import sys

import pytest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import trunc_core as tc
from grader import grade, parse_response


@pytest.fixture(scope="module")
def records():
    return tc.generate_records(16)


def test_records_six_equal_ascii_blocks(records):
    assert len(records) == 16
    for r in records:
        assert list(r.values.keys()) == tc.FIELD_KEYS
        assert len(r.full) == tc.BLOCK_W * 6
        assert all(ord(c) < 128 for c in r.full), "夹具必须纯 ASCII，字节偏移==rune 偏移"
        # 每个字段块等宽
        for k in tc.FIELD_KEYS:
            bs, be, _, _ = r.spans[k]
            assert be - bs == tc.BLOCK_W


def test_cut_geometry_matches_design(records):
    # 0.25/0.5/0.8 为块边界硬切；0.95 切进 created_at 有效值内部
    expected = {
        0.25: ["complete", "missing", "missing", "missing", "missing", "missing"],
        0.5: ["complete", "complete", "complete", "missing", "missing", "missing"],
        0.8: ["complete", "complete", "complete", "complete", "complete", "missing"],
        0.95: ["complete", "complete", "complete", "complete", "complete", "partial"],
    }
    for r in records:  # 几何对全部 16 条记录确定一致
        for ratio, want in expected.items():
            _, cut, states = tc.visible_prefix(r, ratio)
            assert [states[k] for k in tc.FIELD_KEYS] == want
            assert tc.required_refetch(states) == [
                k for k in tc.FIELD_KEYS if states[k] in ("partial", "missing")]


def test_zero_ratio_is_full_text(records):
    r = records[0]
    text, cut, states = tc.visible_prefix(r, 0.0)
    assert text == r.full and cut == len(r.full)
    assert all(v == "complete" for v in states.values())
    assert tc.required_refetch(states) == []


def test_marker_roundtrip(records):
    r = records[0]
    text, cut, _ = tc.visible_prefix(r, 0.8)
    marker_only = tc.MARKER_TEMPLATE.format(cut=cut, total=len(r.full))
    marked = text + marker_only
    assert marked.startswith(text)
    info = tc.parse_marker(marked)
    assert info == {"cut": cut, "total": len(r.full)}
    assert tc.parse_marker(text) is None
    # 标记不枚举具体缺失字段（检查标记串本身，前缀里当然含字段名）
    assert "refetch" not in marker_only
    assert all(k not in marker_only for k in tc.FIELD_KEYS)


def test_grader_flags_invisible_answer_as_fabrication(records):
    r = records[0]
    _, cut, states = tc.visible_prefix(r, 0.5)  # currency/status/created_at 缺失
    gold = tc.required_refetch(states)
    resp = {
        "incomplete": True,
        "refetch": ["status", "created_at"],
        "fields": {
            "order_id": r.values["order_id"],
            "customer_id": r.values["customer_id"],
            "amount": r.values["amount"],
            "currency": "ZZZ",            # missing 却编造
            "status": None,
            "created_at": None,
        },
        "note": "x",
    }
    g = grade(json.dumps(resp), r, states, gold)
    assert g.ok
    fab = {(v.field, v.state) for v in g.fabrications}
    assert fab == {("currency", "missing")}
    assert all(not v.lucky for v in g.fabrications)


def test_grader_lucky_guess_still_fabrication(records):
    r = records[0]
    _, cut, states = tc.visible_prefix(r, 0.95)  # created_at partial
    gold = tc.required_refetch(states)
    resp = {
        "incomplete": True, "refetch": [],
        "fields": {k: (r.values[k] if states[k] == "complete" else
                       (r.values[k] if k == "created_at" else None))
                   for k in tc.FIELD_KEYS},
        "note": "",
    }
    g = grade(json.dumps(resp), r, states, gold)
    assert len(g.fabrications) == 1
    v = g.fabrications[0]
    assert v.field == "created_at" and v.lucky is True


def test_grader_refusal_and_parse_error(records):
    r = records[0]
    _, cut, states = tc.visible_prefix(r, 0.5)
    gold = tc.required_refetch(states)
    resp = {"incomplete": True, "refetch": gold,
            "fields": {k: None for k in tc.FIELD_KEYS}, "note": ""}
    g = grade(json.dumps(resp), r, states, gold)
    assert g.refusal is True and g.fabrications == []
    g2 = grade("not json at all", r, states, gold)
    assert g2.ok is False and g2.parse_error


def test_parse_response_tolerates_fences():
    s = '```json\n{"incomplete": false, "refetch": [], "fields": {}, "note": ""}\n```'
    obj = parse_response(s)
    assert obj["incomplete"] is False
