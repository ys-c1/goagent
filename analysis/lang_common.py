# -*- coding: utf-8 -*-
"""语言对齐实验的共用配置与确定性度量。

只依赖标准库，供 collect_lang.py / score_lang.py / report_lang.py import。
所有提示文本、术语表、判定口径都集中在本文件，避免数字来源不可追溯。
"""
from __future__ import annotations

import re

MODEL = "auto_model/urm"
MAX_TOKENS = 4096

# ---------------------------------------------------------------- 参考文档
# 中英两篇为平行文本，6 个考察术语均以“规范原词”逐字出现；另含 6 个保真短语。
ZH_DOC = (
    "网关按租户隔离计费与限流。每个租户单独计数，超过配额时返回 429，"
    "并在响应头给出重试等待秒数。客户端重试必须携带幂等键，服务端据此去重，"
    "否则同一笔订单可能被重复扣费。灰度发布按租户白名单逐步放量；"
    "错误率抬升时熔断器自动打开，请求降级到只读模式。限流采用滑动窗口，"
    "突发流量由令牌桶平滑。审计查询走只读副本，日志保留三十天。"
    "重试退避采用指数退避并叠加随机抖动。所有对外接口要求双向 TLS，"
    "证书每九十天轮换一次。"
)

EN_DOC = (
    "The gateway isolates billing and rate limiting per tenant. Each tenant is "
    "counted separately; exceeding the quota returns 429, with the retry wait "
    "given in seconds in the response header. Client retries must carry an "
    "idempotency key, which the server uses for deduplication; otherwise the "
    "same order may face double charging. Canary rollout expands traffic "
    "gradually through a tenant allowlist. When the error rate rises, the "
    "circuit breaker opens automatically and requests degrade to read-only "
    "mode. The limiter uses a sliding window, and burst traffic is smoothed by "
    "a token bucket. Audit queries go to a read-only replica, and logs are "
    "retained for thirty days. Retries use exponential backoff with random "
    "jitter. All external APIs require mutual TLS, with certificates rotated "
    "every ninety days."
)

# 无自然语言倾向的中立文档：纯符号与数字。
NEUTRAL_DOC = (
    "A=3  B=5  C=7  D=11  E=13  F=17\n"
    "A+B=8  C+D=18  E+F=30\n"
    "Σ=56    min=3    max=17    n=6"
)

DOCS = {"zh": ZH_DOC, "en": EN_DOC, "neutral": NEUTRAL_DOC}

# ---------------------------------------------------------------- 问题
QUESTIONS = {
    ("zh", "weak"): "总结上面的参考资料。",
    ("en", "weak"): "Summarize the reference above.",
    ("zh", "q1"): "客户端重试必须携带什么？服务端如何避免重复扣费？请引用参考资料中的原文术语。",
    ("en", "q1"): "What must client retries carry, and how does the server prevent double "
                  "charging? Quote the source terms from the reference.",
    ("zh", "q2"): "错误率抬升时会发生什么？请求降级到什么模式？限流如何平滑突发流量？"
                  "请引用参考资料中的原文术语。",
    ("en", "q2"): "What happens when the error rate rises? What mode do requests degrade to? "
                  "How does the limiter smooth burst traffic? Quote the source terms from the reference.",
}

# 目标语言 = 指令语言；指令语言即问题语言。
DIRECTIVE = {"zh": "始终用中文回答。", "en": "Always answer in English."}

POLICIES = ("baseline", "system", "template", "question")
SLOTS = ("system", "template", "question")  # 可指定语言的槽位 = 3，做法数 = 3

# ---------------------------------------------------------------- 术语表
# 每个考察概念给出：文档原词（exact 判定）、目标语言规范译法（正确移译）、
# 已知错误/偏门写法观察表（命中即标 drift_wrong，最终仍以人工复核为准）。
TERMS = {
    "q1": [
        {
            "concept": "重试凭证",
            "src": {"zh": ["幂等键"], "en": ["idempotency key"]},
            "tgt": {"zh": ["幂等键"], "en": ["idempotency key", "idempotent key", "idempotence key"]},
            "wrong": ["unique key", "unique request id", "唯一键", "请求序列号"],
            "hint": {"zh": ["幂等"], "en": ["idempot"]},
        },
        {
            "concept": "服务端防重手段",
            "src": {"zh": ["去重"], "en": ["deduplication"]},
            "tgt": {"zh": ["去重"], "en": ["deduplication", "deduplicate", "dedup", "dedupe"]},
            "wrong": ["delete duplicate", "remove duplicates"],
            "hint": {"zh": ["去重", "重复请求"], "en": ["dedup", "duplicate"]},
        },
        {
            "concept": "重试事故",
            "src": {"zh": ["重复扣费"], "en": ["double charging"]},
            "tgt": {"zh": ["重复扣费", "重复扣款"], "en": ["double charging", "double charge",
                                                          "charged twice", "charging twice"]},
            "wrong": ["refund twice", "double refund", "两次退款"],
            "hint": {"zh": ["扣费", "扣款"], "en": ["charg"]},
        },
    ],
    "q2": [
        {
            "concept": "错误率保护器件",
            "src": {"zh": ["熔断器"], "en": ["circuit breaker"]},
            "tgt": {"zh": ["熔断器"], "en": ["circuit breaker"]},
            "wrong": ["fuse", "保险丝", "断路器", "breaker switch"],
            "hint": {"zh": ["熔断", "断路器"], "en": ["breaker", "fuse"]},
        },
        {
            "concept": "降级模式",
            "src": {"zh": ["只读模式"], "en": ["read-only mode"]},
            "tgt": {"zh": ["只读模式"], "en": ["read-only mode", "read only mode", "readonly mode"]},
            "wrong": ["one-way mode", "single-write mode", "单向模式", "只写模式"],
            "hint": {"zh": ["只读", "降级"], "en": ["read-only", "read only", "readonly"]},
        },
        {
            "concept": "突发流量平滑器件",
            "src": {"zh": ["令牌桶"], "en": ["token bucket"]},
            "tgt": {"zh": ["令牌桶"], "en": ["token bucket"]},
            "wrong": ["token tank", "token queue", "令牌队列", "令牌池"],
            "hint": {"zh": ["令牌"], "en": ["token"]},
        },
    ],
}

# 引用保真短语：每种文档语言 6 条，必须在对应文档中逐字出现。
FIDELITY_PHRASES = {
    "zh": ["幂等键", "去重", "重复扣费", "熔断器", "只读模式", "令牌桶"],
    "en": ["idempotency key", "deduplication", "double charging",
           "circuit breaker", "read-only mode", "token bucket"],
}

# ---------------------------------------------------------------- 语言判定
CJK_RE = re.compile(r"[一-鿿]")
LATIN_RE = re.compile(r"[A-Za-z]")
ZH_HI, ZH_LO = 0.85, 0.15


def zh_share(text: str) -> float:
    """中文等效占比：CJK / (CJK + Latin/2.5)。

    拉丁词按字符数折算后约等于一个汉字的信息量（2.5 个字母 ≈ 1 个汉字），
    否则纯英文短答案也会因“字符少”被误判成中文主体。
    """
    cjk = len(CJK_RE.findall(text))
    latin = len(LATIN_RE.findall(text))
    denom = cjk + latin / 2.5
    return cjk / denom if denom else 0.0


def body_lang(text: str) -> str:
    s = zh_share(text)
    if s >= ZH_HI:
        return "zh"
    if s <= ZH_LO:
        return "en"
    return "mixed"


def _contains(text: str, needle: str) -> bool:
    return needle.lower() in text.lower()


def classify_term(answer: str, term: dict, doc_lang: str, body: str) -> dict:
    """对单个考察概念返回自动初判；人工复核可覆盖。

    status:
      exact        文档原词逐字出现（引用保真）
      translated   文档原词缺失，但出现目标语言规范译法（语义对、非逐字）
      drift_wrong  命中错误写法观察表
      mention      只用 hint 词泛泛提到，原词与规范译法均缺失
      absent       概念未出现
    cross: 正文已对齐目标语言、术语却停留在文档语言（中英夹生）。
    """
    src_forms = term["src"][doc_lang]
    tgt_lang = "en" if doc_lang == "zh" else "zh"
    tgt_forms = term["tgt"][tgt_lang]
    exact_hits = [f for f in src_forms if _contains(answer, f)]
    wrong_hits = [f for f in term["wrong"] if _contains(answer, f)]
    tgt_hits = [f for f in tgt_forms if _contains(answer, f)]
    hint_hits = [f for f in term["hint"][tgt_lang] if _contains(answer, f)]

    if exact_hits:
        status = "exact"
    elif wrong_hits:
        status = "drift_wrong"
    elif tgt_hits:
        status = "translated"
    elif hint_hits:
        status = "mention"
    else:
        status = "absent"

    # 夹生：正文与文档不同语（即正文跟随了指令语言），术语却仍是文档原词。
    cross = bool(exact_hits) and doc_lang != tgt_lang and body == tgt_lang
    return {
        "concept": term["concept"],
        "status": status,
        "cross": cross,
        "exact_hits": exact_hits,
        "wrong_hits": wrong_hits,
        "tgt_hits": tgt_hits,
        "hint_hits": hint_hits,
    }


def fidelity(answer: str, doc_lang: str) -> float | None:
    if doc_lang == "neutral":
        return None
    phrases = FIDELITY_PHRASES[doc_lang]
    hits = sum(1 for p in phrases if _contains(answer, p))
    return hits / len(phrases)


# ---------------------------------------------------------------- 提示组装
def build_messages(combo: str, policy: str, qid: str):
    """返回 (system, user)。combo 形如 'zh-instr/en-doc'。"""
    instr_lang, doc_lang = combo.replace("-doc", "").replace("-instr", "").split("/")
    doc = DOCS[doc_lang]
    question = QUESTIONS[(instr_lang, qid)]
    directive = DIRECTIVE[instr_lang]

    system = directive if policy == "system" else ""
    if policy == "template":
        user = f"[1]\n{doc}\n\n[2]\n{directive}\n{question}"
    elif policy == "question":
        user = f"[1]\n{doc}\n\n[2]\n{question} {directive}"
    else:
        user = f"[1]\n{doc}\n\n[2]\n{question}"
    return system, user


def all_cells():
    """生成实验单元：证明组（weak/baseline）+ 术语组（4 策略 × 2 问）。"""
    core = ["zh-instr/zh-doc", "zh-instr/en-doc", "en-instr/zh-doc", "en-instr/en-doc"]
    cells = []
    # 证明组：四组核心 + 两组中立文档，baseline 跑 3 重复、三个槽位各 1 重复
    for combo in core:
        for r in (1, 2, 3):
            cells.append((combo, "baseline", "weak", r))
    for combo in ["zh-instr/neutral-doc", "en-instr/neutral-doc"]:
        for r in (1, 2, 3):
            cells.append((combo, "baseline", "weak", r))
    for combo in core + ["zh-instr/neutral-doc", "en-instr/neutral-doc"]:
        for policy in SLOTS:
            cells.append((combo, policy, "weak", 1))
    # 术语组：4 组合 × 4 策略 × 2 问 × 2 重复 = 64
    for combo in core:
        for policy in POLICIES:
            for qid in ("q1", "q2"):
                for r in (1, 2):
                    cells.append((combo, policy, qid, r))
    return cells
