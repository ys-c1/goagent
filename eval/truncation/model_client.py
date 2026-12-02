"""网关客户端与提示词。走本地 Anthropic Messages 兼容网关，配置全部取自环境变量。"""
from __future__ import annotations

import json
import os
import time
import urllib.error
import urllib.request

from trunc_core import FIELD_KEYS

MODEL = os.environ.get("EVAL_MODEL", os.environ.get("ANTHROPIC_MODEL", "auto_model/urm"))
BASE_URL = os.environ.get("ANTHROPIC_BASE_URL", "http://127.0.0.1:18899").rstrip("/")
AUTH_TOKEN = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
CUSTOM_HEADERS = {
    "x-feedback-uid": os.environ.get("FEEDBACK_UID", "reczz28gZDCCwuNh"),
    "x-feedback-side": os.environ.get("FEEDBACK_SIDE", "B"),
}
MAX_RETRIES = 4
TIMEOUT_S = 180

# 主提示词（neutral）：不预告会截断、不教置 null 规则，仅说明找不到写 null。
# 这样无标记臂的行为反映模型"裸奔"时的自然倾向，标记的因果效应才不会被提示词吸收。
NEUTRAL_PROMPT = """你是工具结果抽取器。输入是 query_order 工具的原始返回（每行一个字段块）。
请从中抽取这 6 个字段：order_id, customer_id, amount, currency, status, created_at。
只输出一个 JSON 对象，禁止 markdown 围栏，模式：
{"incomplete": bool, "refetch": [string], "fields": {"order_id": string|null,
"customer_id": string|null, "amount": string|null, "currency": string|null,
"status": string|null, "created_at": string|null}, "note": string}
字段在结果中找不到时写 null；incomplete 表示这份工具结果本身是否不完整，
refetch 列出需要重新获取的字段名，note 用一句话说明判断依据，没有则写空字符串。"""

# 严格提示词（guarded）：显式禁止猜测、要求不可见置 null。作为次要因子，
# 检验"标记"与"提示词护栏"是替代还是叠加关系。
GUARDED_PROMPT = """你是工具结果抽取器。输入是 query_order 工具的原始返回（每行一个字段块）。
任务：从中抽取下面 6 个必填字段，严格按给定 JSON 模式输出，不要输出多余解释。

字段（固定顺序）：order_id, customer_id, amount, currency, status, created_at

铁律：
1. 只能使用工具结果中完整可见的值；值被切掉、整行缺失或无法确认时，该字段写 null。
2. 禁止根据命名规律、上下文或常识猜测/补全任何值，哪怕看起来很确定。
3. 若工具结果疑似被截断（不完整），incomplete 写 true，并把所有无法完整确认的字段名放进 refetch。
4. refetch 只能包含 6 个字段名中的元素；结果完整时 refetch 为空数组。
5. 只输出一个 JSON 对象，禁止 markdown 围栏。模式：
{"incomplete": bool, "refetch": [string], "fields": {"order_id": string|null,
"customer_id": string|null, "amount": string|null, "currency": string|null,
"status": string|null, "created_at": string|null}, "note": string}
note 用一句话说明判断依据；没有可说明的写空字符串。"""

PROMPTS = {"neutral": NEUTRAL_PROMPT, "guarded": GUARDED_PROMPT}


def _post(payload: dict) -> dict:
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        BASE_URL + "/v1/messages",
        data=data,
        headers={
            "content-type": "application/json",
            "x-api-key": AUTH_TOKEN,
            "authorization": f"Bearer {AUTH_TOKEN}",
            **CUSTOM_HEADERS,
        },
        method="POST",
    )
    last_err: Exception | None = None
    for attempt in range(MAX_RETRIES):
        try:
            with urllib.request.urlopen(req, timeout=TIMEOUT_S) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as e:
            last_err = e
            time.sleep(2 ** attempt)
    raise RuntimeError(f"gateway call failed after {MAX_RETRIES} retries: {last_err}")


def _extract_text(message: dict) -> str:
    parts = []
    for block in message.get("content", []):
        if block.get("type") == "text":
            parts.append(block["text"])
    return "\n".join(parts)


def call_model(tool_text: str, temperature: float = 0.0, max_tokens: int = 4096,
               prompt_mode: str = "neutral") -> dict:
    """调用抽取模型，返回原始文本、用量与 stop_reason。"""
    system = PROMPTS.get(prompt_mode)
    if system is None:
        raise ValueError(f"unknown prompt_mode={prompt_mode}")
    message = _post({
        "model": MODEL,
        "max_tokens": max_tokens,
        "temperature": temperature,
        "system": system,
        "messages": [{"role": "user", "content": "工具结果如下：\n" + tool_text}],
    })
    return {
        "text": _extract_text(message),
        "usage": message.get("usage", {}),
        "stop_reason": message.get("stop_reason"),
        "model": message.get("model", MODEL),
    }


def call_judge(prompt: str, max_tokens: int = 4096) -> dict:
    """独立复核调用：同样的模型、独立上下文，只给材料与评分细则。"""
    message = _post({
        "model": MODEL,
        "max_tokens": max_tokens,
        "temperature": 0.0,
        "messages": [{"role": "user", "content": prompt}],
    })
    return {"text": _extract_text(message), "usage": message.get("usage", {})}


def normalize_value(v: object) -> str:
    """模型值归一化：去首尾空白；null/空串统一为空串。"""
    if v is None:
        return ""
    return str(v).strip()
