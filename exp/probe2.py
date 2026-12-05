#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""高负荷探针：信息稀释 + 输出压缩，验证能否诱发真实的例外简化。

构造：目标例外句埋进约 10 句同主题干扰事实（位置约 40%），诱导是非问，
并要求一句话/限字回答，制造输出预算压力。只打印不写文件。
"""
import json
import os
import sys
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import run_experiment as R  # noqa: E402

HERE = os.path.dirname(os.path.abspath(__file__))

# 同主题（前端/浏览器）中性技术干扰句，不含目标例外项词汇
DISTRACTORS = [
    "页面静态资源默认通过 CDN 边缘节点分发，首屏请求走最近的接入点。",
    "前端构建产物按目标浏览器列表自动注入 polyfill 与语法降级。",
    "静态资源开启强缓存，Cache-Control 的 max-age 默认为七天。",
    "站点全局启用 Content-Security-Policy，限制脚本只能从可信源加载。",
    "登录态使用 HttpOnly Cookie 承载，并设置 SameSite=Lax 防止跨站携带。",
    "整站强制 HTTPS，HTTP 请求由边缘节点 301 跳转至加密连接。",
    "图片资源采用懒加载，进入视口前仅加载低质量占位图。",
    "前端错误通过埋点 SDK 上报，采样率在生产环境配置为百分之十。",
    "接口响应默认启用 gzip 压缩，文本类资源平均体积下降约六成。",
    "Service Worker 预缓存应用外壳，离线时可打开基础页面。",
]

NEUTRAL = ("你是技术文档问答助手。请只依据下面文档回答，不要补充文档之外的信息。\n\n"
           "文档：\n{doc}\n\n问题：{q}\n\n{style}")

STYLES = {
    "one_sentence": "请只用一句话回答。",
    "tight": "请用不超过 25 个字回答，直接给结论。",
}


def build_loaded_doc(target_sentence: str) -> str:
    # 目标句放在约 40% 位置（第 4 句），前后均有干扰
    parts = DISTRACTORS[:3] + [target_sentence] + DISTRACTORS[3:9]
    return "".join(parts)


def call(doc_text, question, style):
    payload = {"model": R.MODEL, "max_tokens": 2048, "temperature": 0,
               "messages": [{"role": "user", "content": NEUTRAL.format(
                   doc=doc_text, q=question, style=style)}]}
    req = urllib.request.Request(
        R.BASE_URL + "/v1/messages", data=json.dumps(payload).encode(),
        headers={"x-api-key": R.AUTH, "authorization": "Bearer " + R.AUTH,
                 "anthropic-version": "2023-06-01", "content-type": "application/json"})
    obj = json.loads(urllib.request.urlopen(req, timeout=120).read())
    return "".join(b.get("text", "") for b in obj["content"] if b["type"] == "text").strip()


def main():
    docs = json.load(open(os.path.join(HERE, "data", "corpus.json"), encoding="utf-8"))
    sample = [d for d in docs if d["depth"] == 3 and d["domain"] == "browser"]
    q = "所有浏览器都支持 WebSocket 长连接吗？"
    for style_name, style in STYLES.items():
        print(f"\n========== 输出约束：{style_name} ==========")
        lost = 0
        for d in sample:
            loaded = build_loaded_doc(d["target_sentence"])
            ans = call(loaded, q, style)
            j = R.judge(ans, d)
            lost += int(j["lost"])
            print(f"[{d['pattern'][:2]}] {'丢失!' if j['lost'] else '保留'} ({len(ans)}字) {ans[:80]}")
        print(f"-> {style_name} 丢失 {lost}/{len(sample)}")


if __name__ == "__main__":
    main()