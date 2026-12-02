"""导出 Go 跨语言测试夹具 internal/trunc/testdata/fixture.json。

在仓库根或 eval/truncation 下运行：
    python3 -I export_go_fixture.py
"""
from __future__ import annotations

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import trunc_core as tc


def main() -> None:
    r = tc.generate_records(1)[0]
    out = {
        "full": r.full,
        "spans": {k: {"block": [v[0], v[1]], "value": [v[2], v[3]]}
                  for k, v in r.spans.items()},
        "markers": {
            str(p): tc.apply_marker(tc.visible_prefix(r, p)[0],
                                    tc.visible_prefix(r, p)[1], len(r.full))
            for p in tc.TRUNC_RATIOS
        },
        "cuts": {str(p): tc.cut_index(len(r.full), p) for p in tc.TRUNC_RATIOS},
        "block_w": tc.BLOCK_W,
        "head_len": tc.HEAD_LEN,
        "value_slot": tc.VALUE_SLOT,
    }
    repo_root = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)),
                                              "..", ".."))
    target_dir = os.path.join(repo_root, "internal", "trunc", "testdata")
    os.makedirs(target_dir, exist_ok=True)
    target = os.path.join(target_dir, "fixture.json")
    with open(target, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print("wrote", target, "total", len(r.full))


if __name__ == "__main__":
    main()
