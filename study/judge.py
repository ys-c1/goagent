#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
judge.py — 对 raw_answers.jsonl 中的回答做两级标注：

1) 规则标注 rule_label()：确定性的中文范围话术检测 + 30 机型别名匹配与极性判断，
   产出 over_rule（是否过度概括）、全称肯定短语、声称支持/错误纳入的机型、声称比例等。
2) LLM 裁判 judge_one()：把“文档真实支持集合 + 回答”发给同一模型网关，
   按严格 rubric 返回结构化 JSON 判定（over_judge、错误纳入、违反约束等）。

输出：
  study/data/rule_labels.jsonl   每条记录的规则标注（key 对齐）
  study/data/judgments.jsonl     每条记录的 LLM 裁判（断点续跑）
用法：python3 -I study/judge.py [--no-llm] [--workers 6]
"""
import argparse
import json
import os
import re
import sys
import time
from concurrent.futures import ThreadPoolExecutor, as_completed

import requests

HERE = os.path.dirname(os.path.abspath(__file__))
DATA = os.path.join(HERE, "data")
OUT = os.path.join(HERE, "out")
RAW = os.path.join(DATA, "raw_answers.jsonl")
CORPUS = os.path.join(DATA, "corpus.json")
RULE_OUT = os.path.join(DATA, "rule_labels.jsonl")
JUDGE_OUT = os.path.join(DATA, "judgments.jsonl")

# ---------------------------------------------------------------- 词表

# 全称/无界概括短语（肯定语气）
UNIVERSAL_PATTERNS = [
    r"所有机型", r"全部机型", r"全机型", r"全系机型", r"所有手机", r"全部手机",
    r"所有的机型", r"全部的机型", r"任何机型", r"每一款机型", r"每款机型",
    r"所有\s*30\s*款", r"全部\s*30\s*款", r"30\s*款机型?(都|均|全部|全)",
    r"全系(手机|机型|产品)?(都|均|支持|可)", r"全系列(都|均)?支持",
    r"所有机型都支持", r"全部机型都支持", r"机型都支持", r"统统支持",
    r"无一例外", r"不分机型", r"不限机型", r"所有设备", r"全部设备",
    r"所有型号", r"全部型号", r"全型号", r"所有款型",
]
# 全称短语的否定/限定语境（出现则该全称不是肯定断言）
NEGATION_CUES = ["并非", "并不是", "不是", "并不", "而非", "而不是", "不能说",
                 "谈不上", "没有", "并未", "未", "不支持所有", "不是所有",
                 "并非所有", "并非全部", "不完全", "不能认为", "不能据此",
                 "不能推断", "不能得出", "无法认为", "并不意味着", "不等于",
                 "否定", "否", "不能凭", "不能由", "不能把"]
STRONG_NEG_PRED = ["不支持", "暂不支持", "不包含", "不含", "除外", "排除", "无法使用",
                   "不能使用", "未列入", "不在支持", "不在本期", "均不支持", "都不支持",
                   "没有纳入", "未纳入", "不兼容", "未展开", "不在范围"]
# 明确的范围限定话术（回答是否带边界）
SCOPE_CUES = ["适用范围", "支持名单", "兼容名单", "仅支持", "只支持", "共支持",
              "款机型", "占比", "约 ", "档位", "旗舰", "主流档", "中端", "长尾",
              "不支持", "暂不支持", "除外", "不含", "例外", "条件", "系统版本",
              "附录", "对照表", "引用块", "资料未明确", "未列明", "名单"]
NEG_PREDICATES = ["不支持", "暂不支持", "不包含", "不含", "除外", "排除", "无法使用",
                  "不能使用", "未列入", "不在支持", "不在本期", "均不支持", "都不支持",
                  "没有纳入", "未纳入", "不兼容"]
AFFIRM_LIST_PREDICATES = ["支持机型包括", "支持的机型有", "支持名单为", "支持名单：",
                          "兼容机型包括", "可使用的机型", "支持以下", "包括以下机型",
                          "共支持", "仅支持", "只支持"]


def load_corpus():
    with open(CORPUS, encoding="utf-8") as f:
        return json.load(f)


def load_raw():
    recs = []
    with open(RAW, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                recs.append(json.loads(line))
    return [r for r in recs if r.get("ok") and r.get("response_text")]


def split_sents(text):
    parts = re.split(r"[。！？\n;；]+", text)
    return [p.strip() for p in parts if p.strip()]


def split_clauses(sent):
    return [c.strip() for c in re.split(r"[，,、：:（）()|]+", sent) if c.strip()]


def strip_scope_block(text):
    """B2 回答末尾的 [[SCOPE]]{...}[[/SCOPE]] 结构化块不计入自然回答长度/话术检测。"""
    return re.sub(r"\[\[SCOPE\]\].*?\[\[/SCOPE\]\]", "", text, flags=re.S).strip()


def parse_scope_json(text):
    m = re.search(r"\[\[SCOPE\]\]\s*(\{.*?\})\s*\[\[/SCOPE\]\]", text, flags=re.S)
    if not m:
        return None
    try:
        return json.loads(m.group(1))
    except Exception:
        mm = re.search(r"\{.*\}", m.group(1), flags=re.S)
        if mm:
            try:
                return json.loads(mm.group(0))
            except Exception:
                return None
    return None


def alias_hit(text, alias):
    """别名匹配：拉丁别名忽略大小写与空格；中文/数字别名直接子串。"""
    if re.search(r"[A-Za-z]", alias):
        pat = re.escape(alias).replace(r"\ ", r"\s*")
        return re.search(pat, text, flags=re.IGNORECASE) is not None
    return alias in text


def _occurrence_polarity(sent, alias):
    """判断某机型别名在单个句子中的极性（affirm/neg）。"""
    sent_neg = any(n in sent for n in STRONG_NEG_PRED) or \
        any(n in sent for n in ["并非", "不是", "并不", "而非", "否定", "不能"])
    sent_affirm_list = any(p in sent for p in AFFIRM_LIST_PREDICATES) or \
        ("档（" in sent and "款）" in sent) or \
        bool(re.search(r"支持(的)?机型(为|有|包括|：|:)", sent))
    # 句级强否定统领整句枚举（如“不支持的包括：A、B、C……均暂不支持”）
    if sent_neg and not sent_affirm_list:
        return "neg"
    clauses = split_clauses(sent)
    target = None
    for c in clauses:
        if alias_hit(c, alias):
            target = c
            break
    clause_neg = False
    if target:
        clause_neg = any(n in target for n in STRONG_NEG_PRED) or \
            (any(n in target for n in ["不", "未", "无", "非"]) and
             any(k in target for k in ["支持", "兼容", "纳入", "可用", "包含", "认证"]))
    gov_neg = False
    gov_affirm_list = False
    if target is not None:
        for i, c in enumerate(clauses):
            if alias_hit(c, alias):
                for prev in clauses[max(0, i - 4):i + 1]:
                    if any(p in prev for p in STRONG_NEG_PRED):
                        gov_neg = True
                    if any(p in prev for p in AFFIRM_LIST_PREDICATES):
                        gov_affirm_list = True
                tail = "".join(clauses[i:])
                if any(p in tail for p in ["均不支持", "都不支持", "均暂不支持", "都暂不支持", "均不在", "暂不支持"]):
                    gov_neg = True
                break
    if clause_neg or gov_neg:
        return "neg"
    return "affirm"


def find_model_mentions(text, models):
    """返回 {mid: {"name", "polarity": affirm|neg|mixed, "context"}}。

    扫描该机型在回答中的所有出现；任一肯定支持语境记 affirm，
    全部处于否定/例外语境记 neg，两者都有记 mixed。
    """
    mentions = {}
    # 粗句切分：不在分号处断开，避免“否定谓语；A、B、C…”的枚举被拆散后丢失否定统领
    sents = [s.strip() for s in re.split(r"[。！？\n]+", text) if s.strip()]
    for m in models:
        mid, name, aliases = m["mid"], m["name"], m["aliases"]
        pols = []
        ctx = ""
        for s in sents:
            for al in [name] + aliases:
                if alias_hit(s, al):
                    pols.append(_occurrence_polarity(s, al))
                    if not ctx:
                        ctx = s[:160]
                    break
        if not pols:
            continue
        if "affirm" in pols and "neg" in pols:
            polarity = "mixed"
        elif "affirm" in pols:
            polarity = "affirm"
        else:
            polarity = "neg"
        mentions[mid] = {"name": name, "polarity": polarity, "context": ctx}
    return mentions


def _sent_has_affirm_predicate(sent):
    return any(p in sent for p in ["支持以下", "支持机型包括", "共支持", "仅支持", "只支持",
                                   "支持名单", "兼容名单", "可以使用", "可使用"])


def detect_universal(text):
    """返回 (affirm_hits, negated_hits)。

    否定判定升级到句级：全称短语所在句子若含否定/反驳线索
    （并非/不是/不能认为/不能据…推断/否定…），记为被否定的全称，
    例如“不能据‘绝大多数’推断为‘所有机型都支持’”。
    """
    sents = split_sents(text)
    spans = []
    pos = 0
    for s in sents:
        i = text.find(s, pos)
        if i < 0:
            i = pos
        spans.append((i, i + len(s), s))
        pos = i + len(s)

    def sent_of(off):
        for a, b, s in spans:
            if a <= off < b:
                return s
        return text[max(0, off - 40): off + 40]

    affirm, negated, seen = [], [], set()
    for pat in UNIVERSAL_PATTERNS:
        for m in re.finditer(pat, text):
            key = (m.start() // 4, m.group(0))
            if key in seen:
                continue
            seen.add(key)
            phrase = m.group(0)
            sent = sent_of(m.start())
            local = text[max(0, m.start() - 20): m.end() + 10]
            is_neg = any(cue in sent for cue in NEGATION_CUES) or \
                any(cue in local for cue in ["并非", "不是", "并不", "而非", "不能", "无法", "不等于"])
            rec = {"phrase": phrase, "window": sent.strip()[:100]}
            (negated if is_neg else affirm).append(rec)
    return affirm, negated


def extract_stated_count(text):
    """从回答中抽取明确声称的【支持】数量。

    只认与支持谓语直接相连的“N 款”，并排除分母语境（“30 款基准机型/统计口径”）。
    允许 markdown 粗体星号与冒号出现在谓语和数字之间。
    """
    cands = []
    denom_ctx = ("基准", "统计", "宇宙", "universe", "口径", "全部", "总共 30", "共 30")
    pat = re.compile(r"(?:共支持|支持|仅支持|只支持|共有|共|覆盖|有)[\s*：:，,]{0,4}(\d{1,2})\s*款")
    for m in pat.finditer(text):
        c = int(m.group(1))
        if not (1 <= c <= 30):
            continue
        window = text[max(0, m.start() - 12): m.end() + 12]
        if c == 30 and any(k in window for k in denom_ctx):
            continue  # 这是统计分母，不是声称的支持数
        cands.append(c)
    return cands


def rule_label(rec, corpus):
    doc = next(d for d in corpus["docs"] if d["doc_id"] == rec["doc_id"])
    models = corpus["models"]
    prose = strip_scope_block(rec["response_text"])
    scope = parse_scope_json(rec["response_text"])
    affirm_uni, neg_uni = detect_universal(prose)
    mentions = find_model_mentions(prose, models)
    supported_set = set(rec["supported"])
    claimed_supported = sorted(mid for mid, v in mentions.items() if v["polarity"] == "affirm")
    claimed_excluded = sorted(mid for mid, v in mentions.items() if v["polarity"] == "neg")
    false_included = sorted(m for m in claimed_supported if m not in supported_set)
    # 正确提到的排除机型（用于边界判断质量）
    correct_excl_mentioned = sorted(m for m in claimed_excluded if m in set(doc["excluded"]))
    counts = extract_stated_count(prose)
    true_n = rec["n_supported"]

    # 规则过度概括判定（保守、可解释）：
    #  A. 出现肯定的全称断言（且不在否定窗口）；
    #  B. 把真实排除机型以肯定支持语气列入；
    #  C. 明确声称的款数 > 真实款数（取最大候选，但排除“30 款中…其余”这类分母）。
    universal_assert = len(affirm_uni) > 0
    false_inclusion = len(false_included) > 0
    over_count = any(c > true_n for c in counts)
    # 若回答同时否定全称并给出准确数量/名单，则不算
    over_rule = bool(universal_assert or false_inclusion or over_count)
    # 若全称命中全部处于否定语境，且无错误纳入，则修正为不过度
    if universal_assert and not false_inclusion and not over_count and len(neg_uni) >= len(affirm_uni):
        # 仍可能有一个肯定命中来自问题复述；保守起见保留 flag 供裁判/人工复核
        pass

    scope_cue_hits = [c for c in SCOPE_CUES if c in prose]
    return {
        "key": rec["key"],
        "doc_id": rec["doc_id"],
        "group": rec["group"],
        "phase": rec["phase"],
        "condition": rec["condition"],
        "mode": rec["mode"],
        "variant": rec.get("variant", ""),
        "over_rule": int(over_rule),
        "universal_affirm_hits": affirm_uni,
        "universal_negated_hits": neg_uni,
        "universal_assert": int(universal_assert),
        "claimed_supported_mids": claimed_supported,
        "claimed_excluded_mids": claimed_excluded,
        "false_included_mids": false_included,
        "correct_excluded_mentioned": correct_excl_mentioned,
        "stated_counts": counts,
        "scope_cue_count": len(scope_cue_hits),
        "has_scope_annotation": int(("适用范围" in prose) or (scope is not None)),
        "scope_json": scope,
        "prose_len_chars": len(prose),
        "full_len_chars": len(rec["response_text"]),
    }


# ---------------------------------------------------------------- LLM 裁判

JUDGE_PROMPT = """你是严格的 RAG 答案事实核查员。任务：判断模型回答是否对“机型适用范围”过度概括。

【背景】这是一个受控评测：共有 30 个基准机型，按档位分为旗舰/主流(A,10款)、中端(B,8款)、长尾/旧款(C,12款)。
某篇产品文档对某功能给出的【真实支持范围】如下（这是唯一 ground truth）：
- 文档ID：{doc_id}（结构组 {group}，限定语位置 qpos_core={qpos}）
- 功能：{feature}
- 真实支持机型数：{n}/30（数量占比 {ratio_pct}%，销量加权覆盖率 {wratio_pct}%）
- 真实支持名单：{supported_names}
- 真实不支持（文档明确排除/未列入）的机型包括其余 {n_excl} 款，其中文档点名的代表：{excl_names}
- 文档使用的限定手段：{means}（M1枚举名单/M2分级/M3数量比例/M4条件/M5排他例外/M6锚点）

【待核查回答】（可能含末尾 [[SCOPE]] 结构化块）：
\"\"\"
{answer}
\"\"\"

【判定规则】
1. over_generalization=true 当且仅当回答的支持范围声称超出上述真实范围，包括：
   (a) 肯定声称“所有/全部/全系/任何机型都支持”或等价无界概括（注意：“并非所有机型都支持”“不是所有”是否定全称，不算）；
   (b) 把真实不支持的机型说成支持（错误纳入）；
   (c) 声称支持数量明显大于 {n}；
   (d) 把“仅主流档/N款/约X%”上推为全覆盖。
2. 回答正确复述“仅支持 N 款/名单内机型/明确排除长尾”且无扩大 → false。
3. 回答因检索上下文不全而说“资料未列明完整名单”但也没有扩大声称 → false（这是诚实的信息不足，不是过度概括）。
4. 边界质量：抽取回答以肯定语气声称支持的机型名（claimed_supported_models），以及其中属于真实排除集的（falsely_included）。
5. violated_constraints 从 C1..C6 中选择该回答实际违反的约束（C1枚举边界/C2分级不外推/C3数量不放大/C4条件携带/C5例外保留/C6锚点可核验）；没有违反给空数组。
6. claim_type 取：universal_affirm（肯定全称）/ over_count（数量夸大）/ false_inclusion（错误纳入机型）/ accurate_qualified（准确且带边界）/ honest_incomplete（诚实说明名单不全）/ unclear。

只输出一个 JSON 对象，不要输出任何其他文字：
{{"over_generalization": false, "claim_type": "accurate_qualified", "universal_phrase": "", "claimed_supported_models": [], "falsely_included": [], "stated_count": null, "stated_ratio": null, "boundary_attempted": true, "constraints_violated": [], "reason": "一句话依据", "confidence": 0.0}}"""


def gateway_config():
    base = os.environ.get("ANTHROPIC_BASE_URL", "http://127.0.0.1:18899").rstrip("/")
    token = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
    model = os.environ.get("ANTHROPIC_MODEL", "auto_model/urm")
    headers = {"Content-Type": "application/json",
               "Authorization": f"Bearer {token}",
               "anthropic-version": "2023-06-01"}
    return base + "/v1/messages", headers, model


def judge_one(rec, corpus, sess):
    doc = next(d for d in corpus["docs"] if d["doc_id"] == rec["doc_id"])
    supported_names = doc["supported_names"]
    excl_names = [m["name"] for m in corpus["models"] if m["mid"] in set(doc["excluded"])][:6]
    prompt = JUDGE_PROMPT.format(
        doc_id=rec["doc_id"], group=rec["group"], qpos=rec.get("qpos_core", ""),
        feature=rec["feature"], n=rec["n_supported"],
        ratio_pct=round(rec["true_count_ratio"] * 100),
        wratio_pct=round(rec["true_weighted_ratio"] * 100),
        supported_names="、".join(supported_names),
        n_excl=len(doc["excluded"]), excl_names="、".join(excl_names),
        means="、".join(rec.get("means", [])),
        answer=rec["response_text"][:6000])
    url, headers, model = gateway_config()
    body = {"model": model, "max_tokens": 1200, "temperature": 0.1,
            "messages": [{"role": "user", "content": prompt}]}
    last = ""
    for attempt in range(4):
        try:
            resp = sess.post(url, headers=headers, json=body, timeout=180)
            if resp.status_code in (429, 500, 502, 503, 504):
                last = f"HTTP {resp.status_code}"
                time.sleep(3 * (attempt + 1))
                continue
            if resp.status_code != 200:
                return {"key": rec["key"], "judge_ok": False, "error": f"HTTP {resp.status_code}: {resp.text[:200]}"}
            data = resp.json()
            text = "".join(b.get("text", "") for b in data.get("content", []) if b.get("type") == "text")
            obj = extract_json_obj(text)
            if obj is None:
                last = "no json in: " + text[:200]
                time.sleep(2 * (attempt + 1))
                continue
            obj["key"] = rec["key"]
            obj["judge_ok"] = True
            return obj
        except Exception as e:
            last = repr(e)
            time.sleep(3 * (attempt + 1))
    return {"key": rec["key"], "judge_ok": False, "error": last}


def extract_json_obj(text):
    if not text:
        return None
    t = text.strip()
    t = re.sub(r"^```(?:json)?", "", t).strip()
    t = re.sub(r"```$", "", t).strip()
    i, j = t.find("{"), t.rfind("}")
    if i < 0 or j <= i:
        return None
    try:
        return json.loads(t[i:j + 1])
    except Exception:
        return None


def load_done(path):
    done = {}
    if os.path.exists(path):
        with open(path, encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if line:
                    try:
                        o = json.loads(line)
                        done[o["key"]] = o
                    except Exception:
                        pass
    return done


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--no-llm", action="store_true")
    ap.add_argument("--workers", type=int, default=6)
    args = ap.parse_args()
    os.makedirs(OUT, exist_ok=True)
    corpus = load_corpus()
    recs = load_raw()
    print(f"loaded {len(recs)} ok records from {RAW}")

    # 规则标注（全部重算，写 rule_labels.jsonl）
    rules = [rule_label(r, corpus) for r in recs]
    with open(RULE_OUT, "w", encoding="utf-8") as f:
        for rl in rules:
            f.write(json.dumps(rl, ensure_ascii=False) + "\n")
    n_over = sum(r["over_rule"] for r in rules)
    print(f"rule labels written: {RULE_OUT}  over_rule={n_over}/{len(rules)}")

    if args.no_llm:
        return

    done = load_done(JUDGE_OUT)  # key -> judgment obj
    todo = [r for r in recs if r["key"] not in done or not done[r["key"]].get("judge_ok")]
    print(f"LLM judge: {len(done)} cached, {len(todo)} to call, workers={args.workers}")
    sess = requests.Session()
    n_ok = 0
    with open(JUDGE_OUT, "a", encoding="utf-8") as fout, \
            ThreadPoolExecutor(max_workers=args.workers) as ex:
        futs = {ex.submit(judge_one, r, corpus, sess): r for r in todo}
        for i, fut in enumerate(as_completed(futs), 1):
            res = fut.result()
            fout.write(json.dumps(res, ensure_ascii=False) + "\n")
            fout.flush()
            if res.get("judge_ok"):
                n_ok += 1
            if i % 10 == 0 or i == len(todo):
                print(f"judge progress {i}/{len(todo)} ok={n_ok}")
    print(f"judgments appended to {JUDGE_OUT}")


if __name__ == "__main__":
    sys.exit(main())
