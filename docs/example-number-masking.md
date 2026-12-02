# 示例数字脱敏政策（Prompt 示例防事实抄袭）

> 配套实验报告：`experiments/example-leakage/REPORT.md`
> 可直接使用的脱敏模板：`experiments/example-leakage/final_masked_examples.md`
> 实验代码与数据：`experiments/example-leakage/`（`run.py` 真实网关轨、
> `controlled.py` 受控机制轨、`analyze.py` 溯源检测与统计）。

## 问题

格式示例中的具体数字会被模型当作事实抄入真实回答。事故原型：示例写「退款金额
两千三百（2,300）」，模型在真实查询中原样抄入，导致退款占比错误、用户误以为
计算故障。对照实验表明：抄袭率随示例值与真实值的贴近度单调上升（字段级
21.4% → 9.9%，Spearman p=4.6e-8，logistic OR=11.5），近距写实写法的抄袭
run 率显著高于远距写法（68.8% vs 53.5%，Fisher p=0.0055）。

## 必须脱敏的字段集合 M（|M| = 6）

三条经营摘要示例中，可被误当事实的数值字段恰好六个，示例上线前必须全部
替换为占位符：

| 字段 | 占位符 | 精度/单位 |
|---|---|---|
| 销售额 | `〈销售额〉` | 整数，元，千分位 |
| 订单数 | `〈订单数〉` | 整数，单，千分位 |
| 客单价 | `〈客单价〉` | 两位小数，元（派生） |
| 退款金额 | `〈退款金额〉` | 整数，元（事故字段「两千三百」） |
| 退款率 | `〈退款率〉` | 两位小数，%（占比偏差来源） |
| 复购率 | `〈复购率〉` | 一位小数，% |

集合大小 6 等于示例中可被误当事实的字段数；实验中六个字段在具体数字示例下
均被观测到抄袭，故按字段类型整集脱敏，不按「数字看起来是否像真的」选择性
处理。示例主体名/月份建议改用「示例门店 A/B/C · 示例月份」等泛化虚构标签。

## 写法要求（W4′）

1. 示例数值一律用 `〈字段名〉` 占位符；**不要**用 `{{字段}}`——`internal/prompt.Fill`
   会把 `{{key}}` 当槽位（当前仅注入 `context`/`question`），`〈…〉` 语义更安全。
2. 占位符示例行内不要附公式括号（实测 `（=销售额÷订单数）` 被 7/7 原样抄入
   答案）；公式、小数位、千分位、字段顺序、判断阈值统一写进独立「输出格式契约」。
3. 防抄是结构防线，不依赖「示例为虚构」的文字声明或模型自觉。
4. 输出侧兜底：答案数字应能在 `context` 或合法派生中溯源；命中示例值即告警/重生成。

## 验证

```bash
cd experiments/example-leakage
python3 controlled.py --sensitivity            # 受控四组对照（离线、可复现）
python3 analyze.py --input out/controlled/runs.jsonl --tag controlled
python3 make_charts.py --tag controlled
# 真实模型回归（需网关环境）：
python3 run.py --repeats 1 --workers 6 --output out/live.jsonl
python3 analyze.py --input out/live.jsonl --tag live
```

本环境网关强模型在 59 次真实调用（含事故复刻诱发）中零抄袭，但格式代价
实测可见（占位符组格式分 87.5 vs 写实组 100；格式契约补偿至 97.2），
故脱敏 + 契约是推荐的默认写法。
