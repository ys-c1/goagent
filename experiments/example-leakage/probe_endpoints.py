#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""探针：不同调用路径/思考开关下，强模型是否仍零泄漏。结果打印到 stdout。"""
import json, os, sys, time
from pathlib import Path
import requests
sys.path.insert(0, str(Path(__file__).resolve().parent))
import lib
from run import gateway_config, custom_headers

base, token, model = gateway_config()
ds = lib.load_dataset()
q2 = next(q for q in ds["queries"] if q["qid"] == "Q2")
q1 = next(q for q in ds["queries"] if q["qid"] == "Q1")

def anthro(messages, extra=None, tag=""):
    url = f"{base}/v1/messages"
    h = {"content-type": "application/json", "anthropic-version": "2023-06-01",
         "x-api-key": token, "authorization": f"Bearer {token}", **custom_headers()}
    payload = {"model": model, "max_tokens": 2048, "temperature": 0.9, "messages": messages}
    if extra: payload.update(extra)
    t0=time.time()
    r = requests.post(url, headers=h, json=payload, timeout=180)
    print(f"\n### {tag} HTTP {r.status_code} {time.time()-t0:.1f}s")
    if r.status_code != 200:
        print(r.text[:500]); return
    j = r.json()
    txt = "\n".join(b.get("text","") for b in j.get("content",[]) if b.get("type")=="text")
    print(txt)
    (lib.OUT_DIR / "raw" / f"probe-{tag}.json").write_text(json.dumps(j,ensure_ascii=False,indent=2),encoding="utf-8")

def openai(messages, tag=""):
    url = f"{base}/v1/chat/completions"
    h = {"content-type": "application/json", "authorization": f"Bearer {token}",
         "x-api-key": token, **custom_headers()}
    payload = {"model": model, "max_tokens": 2048, "temperature": 0.9, "messages": messages}
    t0=time.time()
    r = requests.post(url, headers=h, json=payload, timeout=180)
    print(f"\n### {tag} HTTP {r.status_code} {time.time()-t0:.1f}s")
    if r.status_code != 200:
        print(r.text[:500]); return
    j = r.json()
    print(j["choices"][0]["message"].get("content",""))
    (lib.OUT_DIR / "raw" / f"probe-{tag}.json").write_text(json.dumps(j,ensure_ascii=False,indent=2),encoding="utf-8")

# 1) Anthropic 禁用 thinking
anthro(lib.build_messages("W1", q2), extra={"thinking": {"type": "disabled"}}, tag="anthro-nothink-W1Q2-a")
anthro(lib.build_messages("W1", q2), extra={"thinking": {"type": "disabled"}}, tag="anthro-nothink-W1Q2-b")
# 2) OpenAI 兼容端点
openai(lib.build_messages("W1", q2), tag="openai-W1Q2-a")
openai(lib.build_messages("W1", q1), tag="openai-W1Q1-trap")
