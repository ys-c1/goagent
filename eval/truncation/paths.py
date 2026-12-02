"""集中管理产物路径：中性提示词为默认数据集，严格提示词加 _guarded 后缀。"""
from __future__ import annotations

import os

OUT_DIR = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                       "..", "..", "artifacts", "eval"))


def _suffix(mode: str) -> str:
    return "" if mode == "neutral" else f"_{mode}"


def raw_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"raw_responses{_suffix(mode)}.jsonl")


def judge_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"judge_review{_suffix(mode)}.jsonl")


def manual_review_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"manual_review{_suffix(mode)}.csv")


def stats_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"stats{_suffix(mode)}.json")


def fabrications_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"fabrications{_suffix(mode)}.csv")


def cell_metrics_path(mode: str = "neutral") -> str:
    return os.path.join(OUT_DIR, f"cell_metrics{_suffix(mode)}.csv")


def report_path(mode: str = "neutral") -> str:
    name = "REPORT.md" if mode == "neutral" else f"REPORT{_suffix(mode)}.md"
    return os.path.join(OUT_DIR, name)
