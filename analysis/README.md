# 指标背离分析（自动字面重合 vs 人工可用性）

针对「自动指标涨到九成、人工评分只有六成」的口径背离，构造 200 条中文 RAG 答案样本
（50 / 150 / 300 / 500 字四档各 50 条，固定种子 `20261203`），完成四项可复现验证：

1. 字面重合与可用性**不同源**（相关/回归/PCA/高重合子群）；
2. 背离在长答案上更明显（分组表 + Cochran–Armitage 趋势检验）；
3. 人工抽检能发现背离、成本随样本量**线性**（蒙特卡洛 + 成本拟合 + 分层抽样）；
4. 背离检测**条件集合 = 4 条 = 可用性维度数**（C1 事实冲突 / C2 要点缺失 / C3 步骤空泛 / C4 冗余跑题），
   并给出四组总表与全部背离明细（长度、条件、占比偏差），含 50 字 S001 与 490 字 S151 两个示例。

## 运行

```bash
python3 analysis/run_study.py
```

依赖：`pandas numpy scipy scikit-learn matplotlib`（系统已装，中文字体使用 Noto Sans CJK SC）。
运行约 10–30 秒，重新生成全部产物。

## 模块

| 文件 | 职责 |
|---|---|
| `study_common.py` | 6 个 RAG 场景语料、文本指标（字符二元组覆盖率/动作分/冗余识别）、四个条件检测器、四维人工量规模型、200 条样本生成（含两个锚点示例） |
| `study_charts.py` | 5 张图（四组均值/背离条数、A–H 散点、相关矩阵、抽检与成本、策略前沿） |
| `study_report.py` | 渲染 `artifacts/metric-divergence/背离分析报告.md` |
| `run_study.py` | 入口：统计检验、蒙特卡洛抽检、条件评估、落盘 CSV/JSON、出图、出报告 |

## 产物（`artifacts/metric-divergence/`）

- `背离分析报告.md`：完整结论与表格（主交付物）
- `data/answers_200.csv`：200 条全字段（答案原文、A、四维人工分、条件位、金标 D、偏差）
- `data/group_summary.csv`：四组总表；`data/divergent_cases.csv`：71 条背离明细
- `data/sampling_cost.csv`：抽检蒙特卡洛与成本；`data/strategy_compare.csv`：策略对比
- `data/condition_by_group.csv`、`data/correlation.csv`、`data/summary.json`
- `figures/fig1..fig5_*.png`

## 口径说明

数据为固定种子的**构造演示样本**：自动重合率与条件触发位由脚本从答案原文真实计算；
人工评分由显式四维量规模型（含噪声与关键缺陷否决）生成，作为模拟专家金标。
接入真实日志时，保留同一管线，把 `build_records` 的构造数据替换为真实答案与人工标注即可。
