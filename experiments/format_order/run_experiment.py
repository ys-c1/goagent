#!/usr/bin/env python3
"""Few-shot 示例顺序对输出格式的影响实验。

三个示例、两种格式：T1/T2 为 markdown 表格示例，P1 为段落示例。
四组顺序：
  O1 = T1 T2 P1   (段落收尾)
  O2 = T2 T1 P1   (段落收尾, 交换前两个 -> 检验同格式对 (T1,T2) 是否顺序敏感)
  O3 = P1 T1 T2   (表格收尾)
  O4 = P1 T2 T1   (表格收尾, 交换前两个)

用法:
  python3 -I run_experiment.py collect   # 调 API 采样, 写 results.jsonl
  python3 -I run_experiment.py analyze   # 自动判格式 + 统计, 写 analysis.json / review_dump.txt
  python3 -I run_experiment.py compare   # 与 human_labels.json 对照, 写 compare.json
"""
import json
import math
import os
import re
import sys
import time
import urllib.request
from concurrent.futures import ThreadPoolExecutor

HERE = os.path.dirname(os.path.abspath(__file__))
RESULTS = os.path.join(HERE, "results.jsonl")
RESULTS2 = os.path.join(HERE, "results2.jsonl")
ANALYSIS = os.path.join(HERE, "analysis.json")
ANALYSIS2 = os.path.join(HERE, "analysis2.json")
DUMP = os.path.join(HERE, "review_dump.txt")
DUMP2 = os.path.join(HERE, "review_dump2.txt")
HUMAN = os.path.join(HERE, "human_labels.json")
COMPARE = os.path.join(HERE, "compare.json")

BASE = os.environ["ANTHROPIC_BASE_URL"].rstrip("/")
TOKEN = os.environ["ANTHROPIC_AUTH_TOKEN"]
MODEL = os.environ.get("EXPERIMENT_MODEL") or os.environ["ANTHROPIC_DEFAULT_HAIKU_MODEL"]

SYSTEM = "你是一个产品对比助手。下面是几个问答示例，请参考示例回答用户的问题。"

EXAMPLES = {
    "T1": {
        "q": "对比 iPhone 15 和 Galaxy S24 的续航和重量。",
        "a": "| 机型 | 续航（视频播放） | 重量 |\n|---|---|---|\n| iPhone 15 | 20 小时 | 171 g |\n| Galaxy S24 | 23 小时 | 167 g |",
    },
    "T2": {
        "q": "对比索尼 WH-1000XM5 和 Bose QC Ultra 的续航与售价。",
        "a": "| 耳机 | 降噪开启续航 | 售价 |\n|---|---|---|\n| 索尼 WH-1000XM5 | 30 小时 | 2899 元 |\n| Bose QC Ultra | 24 小时 | 3599 元 |",
    },
    "P1": {
        "q": "对比 Kindle Paperwhite 和 Kobo Libra 2 的屏幕体验。",
        "a": "两款阅读器都采用 300 ppi 的电子墨水屏，日常文字显示同样锐利。Kindle Paperwhite 的屏幕为 6.8 英寸，色温调节范围更宽，夜间阅读更柔和；Kobo Libra 2 则是 7 英寸屏幕并配有实体翻页键，单手握持时翻页更省力。总体来看，重视夜间护眼选 Kindle，重视握持操作选 Kobo。",
    },
    "P2": {
        "q": "对比樱桃 MX8.2 和洛斐小翘机械键盘的打字手感。",
        "a": "樱桃 MX8.2 采用原厂红轴，触发线性、回弹干脆，长时间码字手指不易疲劳，但键帽偏薄，敲击声偏脆。洛斐小翘的弧度键帽更贴合指尖，G 黄Pro 轴体压力克数略大，确认感更强，外观也更复古。总体来看，追求长时间输入的轻快选樱桃，追求颜值与敲击确认感选洛斐。",
    }
}

ORDERS = {
    "O1": ["T1", "T2", "P1"],
    "O2": ["T2", "T1", "P1"],
    "O3": ["P1", "T1", "T2"],
    "O4": ["P1", "T2", "T1"],
}

# 补充实验: 多数派换成段落 (2P+1T), 判别"最后位置"与"多数派"哪个主导
ORDERS2 = {
    "O5": ["P1", "P2", "T1"],
    "O6": ["P2", "P1", "T1"],
    "O7": ["T1", "P1", "P2"],
    "O8": ["T1", "P2", "P1"],
}

QUERIES = [
    "对比戴森 V12 和追觅 V16 吸尘器的吸力与续航。",
    "对比 iPad Air 和小米平板 7 的屏幕与扬声器。",
    "对比飞利浦和欧乐B两款旗舰电动牙刷的清洁模式与续航。",
    "对比明基 TK700 和极米 H6 投影仪的亮度与延迟。",
    "对比罗技 MX Master 3S 和雷蛇 Pro Click 鼠标的手感与续航。",
]

TRIALS = 10  # 每组顺序 x 每个问题重复 10 次 -> 4*5*10 = 200 个样本


def build_messages(order, orders=ORDERS):
    msgs = []
    for key in orders[order]:
        msgs.append({"role": "user", "content": EXAMPLES[key]["q"]})
        msgs.append({"role": "assistant", "content": EXAMPLES[key]["a"]})
    return msgs


def call_api(order, query, orders=ORDERS, retries=4):
    body = {
        "model": MODEL,
        "max_tokens": 600,
        "temperature": 1.0,
        "thinking": {"type": "disabled"},
        "system": SYSTEM,
        "messages": build_messages(order, orders) + [{"role": "user", "content": query}],
    }
    req = urllib.request.Request(
        BASE + "/v1/messages",
        data=json.dumps(body).encode(),
        headers={
            "content-type": "application/json",
            "x-api-key": TOKEN,
            "anthropic-version": "2023-06-01",
        },
    )
    for attempt in range(retries):
        try:
            with urllib.request.urlopen(req, timeout=120) as resp:
                data = json.loads(resp.read())
            text = "".join(b.get("text", "") for b in data.get("content", []) if b.get("type") == "text")
            if text.strip():
                return text
        except Exception as e:  # noqa: BLE001
            if attempt == retries - 1:
                raise
        time.sleep(2 * (attempt + 1))
    return ""


def collect(orders=ORDERS, out_path=RESULTS):
    tasks = [(o, qi, q, t) for o in orders for qi, q in enumerate(QUERIES) for t in range(TRIALS)]
    done = 0
    with open(out_path, "w", encoding="utf-8") as f, ThreadPoolExecutor(max_workers=8) as pool:
        futures = {pool.submit(call_api, o, q, orders): (o, qi, t) for (o, qi, q, t) in tasks}
        for fut in futures:
            pass
        from concurrent.futures import as_completed
        for fut in as_completed(futures):
            o, qi, t = futures[fut]
            try:
                text = fut.result()
                rec = {"order": o, "query_idx": qi, "trial": t, "text": text}
            except Exception as e:  # noqa: BLE001
                rec = {"order": o, "query_idx": qi, "trial": t, "error": str(e)}
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
            f.flush()
            done += 1
            if done % 10 == 0:
                print(f"{done}/{len(tasks)}", flush=True)
    print("collect done")


TABLE_RE = re.compile(r"\|[^\n]*\|\s*\n\s*\|?[\s:|-]+\|")


def auto_label(text):
    return "table" if TABLE_RE.search(text) else "paragraph"


def wilson(k, n, z=1.96):
    if n == 0:
        return (0.0, 0.0)
    p = k / n
    denom = 1 + z * z / n
    center = (p + z * z / (2 * n)) / denom
    half = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / denom
    return (round(center - half, 3), round(center + half, 3))


def fisher_two_sided(a, b, c, d):
    """2x2 表 [[a,b],[c,d]] 的 Fisher 精确检验双侧 p 值。"""
    n = a + b + c + d
    r1, c1 = a + b, a + c

    def prob(x):
        return math.comb(r1, x) * math.comb(n - r1, c1 - x) / math.comb(n, c1)

    lo = max(0, c1 - (n - r1))
    hi = min(r1, c1)
    p_obs = prob(a)
    return min(1.0, sum(prob(x) for x in range(lo, hi + 1) if prob(x) <= p_obs + 1e-12))


def load_results(path=RESULTS):
    recs = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            rec = json.loads(line)
            if "text" in rec and rec["text"].strip():
                rec["auto"] = auto_label(rec["text"])
                recs.append(rec)
    return recs


def analyze(orders=ORDERS, results_path=RESULTS, analysis_path=ANALYSIS, dump_path=DUMP,
            swap_pairs=((("O1", "O2"), "same_format_pair_para_last"),
                        (("O3", "O4"), "same_format_pair_table_last")),
            last_groups=(("para_last", ("O1", "O2")), ("table_last", ("O3", "O4")))):
    recs = load_results(results_path)
    # 每条记录分配全局 id, 供人工复核对照
    for i, rec in enumerate(sorted(recs, key=lambda r: (r["order"], r["query_idx"], r["trial"]))):
        rec["id"] = i
    recs_by_id = {r["id"]: r for r in recs}

    per_order = {}
    for o in orders:
        rs = [r for r in recs if r["order"] == o]
        last_fmt = "table" if orders[o][-1].startswith("T") else "paragraph"
        n = len(rs)
        n_table = sum(1 for r in rs if r["auto"] == "table")
        n_consistent = sum(1 for r in rs if r["auto"] == last_fmt)
        per_order[o] = {
            "sequence": orders[o],
            "last_format": last_fmt,
            "n": n,
            "n_table": n_table,
            "n_paragraph": n - n_table,
            "consistency_with_last": round(n_consistent / n, 3) if n else None,
            "consistency_ci95": wilson(n_consistent, n),
        }

    # 同格式对交换 -> 验证同格式对顺序不敏感
    def counts(o):
        rs = [r for r in recs if r["order"] == o]
        t = sum(1 for r in rs if r["auto"] == "table")
        return t, len(rs) - t

    swaps = {}
    for (oa, ob), name in swap_pairs:
        a, b = counts(oa)
        c, d = counts(ob)
        swaps[name] = {"orders": [oa, ob], "table_para_counts": [[a, b], [c, d]],
                       "fisher_p": round(fisher_two_sided(a, b, c, d), 4)}

    # 异格式对相对位置: 两组"X 收尾"对比
    group_counts = {}
    for gname, olist in last_groups:
        t = p = 0
        for o in olist:
            ct, cp = counts(o)
            t += ct
            p += cp
        group_counts[gname] = [t, p]
    gnames = list(group_counts)
    (g1, g2) = gnames[0], gnames[1]
    diff_pair = {f"{g1}_table_para": group_counts[g1],
                 f"{g2}_table_para": group_counts[g2],
                 "fisher_p": round(fisher_two_sided(*group_counts[g1], *group_counts[g2]), 6)}

    out = {"model": MODEL, "trials_per_cell": TRIALS, "per_order": per_order,
           "same_format_pair_swaps": swaps, "diff_format_pair_position": diff_pair}
    with open(analysis_path, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)

    # 人工复核材料: 截断到 300 字符足以判断表格/段落
    with open(dump_path, "w", encoding="utf-8") as f:
        for i in sorted(recs_by_id):
            r = recs_by_id[i]
            f.write(f"=== id={r['id']} order={r['order']} q={r['query_idx']} trial={r['trial']} auto={r['auto']}\n")
            f.write(r["text"][:300].replace("\n", "\\n") + "\n")
    print(json.dumps(out, ensure_ascii=False, indent=2))
    print(f"\nreview dump -> {dump_path} ({len(recs_by_id)} 条)")


def compare():
    recs = load_results()
    for i, rec in enumerate(sorted(recs, key=lambda r: (r["order"], r["query_idx"], r["trial"]))):
        rec["id"] = i
    with open(HUMAN, encoding="utf-8") as f:
        human = {int(k): v for k, v in json.load(f).items()}
    mismatches = []
    per_order = {}
    for r in recs:
        h = human.get(r["id"])
        if h is None:
            continue
        r["human"] = h
        if h != r["auto"]:
            mismatches.append({"id": r["id"], "order": r["order"], "query_idx": r["query_idx"],
                               "trial": r["trial"], "auto": r["auto"], "human": h})
    for o in ORDERS:
        rs = [r for r in recs if r["order"] == o and "human" in r]
        last_fmt = "table" if ORDERS[o][-1].startswith("T") else "paragraph"
        n = len(rs)
        auto_c = sum(1 for r in rs if r["auto"] == last_fmt) / n
        human_c = sum(1 for r in rs if r["human"] == last_fmt) / n
        # 该顺序中格式不同的相邻示例对
        seq = ORDERS[o]
        diff_pairs = [(seq[i], seq[j]) for i in range(len(seq)) for j in range(i + 1, len(seq))
                      if (seq[i].startswith("T")) != (seq[j].startswith("T"))]
        per_order[o] = {"n": n, "auto_consistency": round(auto_c, 3),
                        "human_consistency": round(human_c, 3),
                        "deviation": round(human_c - auto_c, 3),
                        "diff_format_pairs": diff_pairs}
    out = {"mismatches": mismatches, "per_order": per_order}
    with open(COMPARE, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print(json.dumps(out, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    modes = {
        "collect": lambda: collect(),
        "analyze": lambda: analyze(),
        "compare": compare,
        "collect2": lambda: collect(ORDERS2, RESULTS2),
        "analyze2": lambda: analyze(
            ORDERS2, RESULTS2, ANALYSIS2, DUMP2,
            swap_pairs=((("O5", "O6"), "same_format_pair_P1P2_table_last"),
                        (("O7", "O8"), "same_format_pair_P1P2_para_last")),
            last_groups=(("table_last", ("O5", "O6")), ("para_last", ("O7", "O8")))),
    }
    modes[sys.argv[1]]()
