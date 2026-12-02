# 否定处理实验包

对应任务：用户查询「不要包含旧版接口的文档」，而现有 BM25 检索（`internal/retrieve`，
CJK bigram + 正向匹配）把旧版文档排在前面。本包用 **100 篇受控中文 API 文档**、
**四组否定句式** 完成三件事的可复现实验：

1. 证明否定词作为普通词进入打分会降低命中质量，且退化幅度与否定结构复杂度相关；
2. 证明「识别否定并排除」能修正排序，但规则会误杀「含目标词但不否定」的句子；
3. 给出 **4 条规则 = 4 种可识别否定结构** 的规则集，并按四组统计误召与人工抽检偏差。

## 一键运行

```bash
bash experiments/negation/run_all.sh
```

或分步：

```bash
python3 -I experiments/negation/build_corpus.py     # 语料/金标/抽检样本 -> artifacts/negation/
go run ./experiments/negation/goverify \
  artifacts/negation/go_input.json artifacts/negation/go_baseline.json  # 真实 Go 检索打分
python3 -I experiments/negation/run_experiment.py   # 全部实验与规则评测
python3 -I experiments/negation/analyze.py          # 人工标注 join 与偏差
python3 -I experiments/negation/make_figures.py      # 配图
```

Python 仅用标准库；Go 程序只 import 仓库内 `goagent/internal/retrieve`，**未改动生产代码**。
`bm25_port.py` 是 `retrieve.go` 的逐分支移植，运行时与 Go 打分逐项比对
（最大误差 ~1.8e-15，排名顺序完全一致，见 `artifacts/negation/port_validation.json`）。

## 文件说明

| 文件 | 作用 |
|---|---|
| `build_corpus.py` | 生成 100 篇文档（new_api 34 / old_api 30 / migration 18 / reference 10 / unrelated 8）、N1–N4 四组否定句、TRAP1–4 陷阱句、21 条查询、120 句人工抽检样本；固定种子 |
| `bm25_port.py` | `internal/retrieve/retrieve.go` 的忠实 Python 移植（terms 分词 + BM25-lite k1=1.2/b=0.75） |
| `rules.py` | **R1–R4 否定规则集**（可执行规范）：跨度解析、小句切分、双重否定抵消、跨小句框架；`classify()` 输出动作 EXCLUDE/KEEP 与查询改写跨度；`baseline_window_flag()` 是朴素窗口基线 |
| `run_experiment.py` | Exp1 自然查询消融 + Exp1b 受控复杂度阶梯（4 级×10 配对）+ Exp2 规则修复多模式 + 规则/基线混淆矩阵，输出全部 CSV/JSON |
| `analyze.py` | join `annotate/manual_labels.csv` 人工标注，输出抽检一致性、四组占比偏差、边界案例与 `report_tables.md` |
| `make_figures.py` | 生成 `artifacts/negation/figures/*.svg` |
| `goverify/main.go` | 用真实 `retrieve.NewIndex/Search` 对语料打文档级/句子级分数 |
| `annotate/annotation_task.csv` | 发给标注者的 120 句样本（仅 sid+原文） |
| `annotate/manual_labels.csv` | 人工逐句标注（polarity/structure/note），本次实验的人工抽检记录 |

## 四组否定结构与规则（规则数 = 4）

| 组 | 结构 | 示例句式 | 规则 | 核心判据 | 动作 |
|---|---|---|---|---|---|
| N1 | 邻域直陈否定 | 本文档**不包含**旧版接口的签名算法说明。 | `R1` | 单一否定标记（不/没/未/没有/不再/并非…）与目标同小句、跨距 ≤4 字 | EXCLUDE |
| N2 | 宽域祈使否定 | 请**不要在生产环境继续调用**旧版接口。 | `R2` | 祈使标记（请不要/请勿/不要/别…）与目标同小句、跨距 ≤16 字 | EXCLUDE |
| N3 | 双重否定/否定转移 | 迁移指南**不能不提到**旧版接口的差异。 | `R3` | 抵消构式（不能不/并非不/不是不/不否认/并非没有…）或「不是A而是B」纠正 | KEEP（有效极性肯定） |
| N4 | 复句转折/条件嵌套 | **虽然**旧版接口已废弃，**但是**不要在新代码中调用它。 | `R4` | 让步/条件框架（虽然/尽管/即使/如果/一旦…）+ 否定与目标跨小句共现 | EXCLUDE |

优先级 R4 > R3 > R2 > R1（复杂结构优先主判），但所有命中都保留在 `fired` 中供归因。

## 主要结果（详见 `artifacts/negation/否定处理实验报告.md`）

- 真实 Go 检索对 Q0「不要包含旧版接口的文档」Top10 含 4 篇 old_api（第 4/6/8/10）；
  复杂查询 Q41 的 Go Top2 均为 old_api。
- 受控阶梯：否定结构给旧文档的增量 BM25 得分四级单调上升 721→882→1018→1207
  （组级 Spearman ρ=1.00，40 刺激对客观复杂度 ρ=0.69）；与无否定控制排名的
  Spearman 0.74→0.61（ρ=−0.80）。
- 规则处理后 21 查询整体 OldApi@10 3.76→0.43、nDCG@10 0.280→0.734；
  Q0 改写模式 nDCG 0.232→0.861、OldApi@10 4→0。
- 全语料规则动作混淆：TP 106 / 误召 FP 37 / 漏判 FN 9 / TN 1240
  （精确率 0.741，召回率 0.922）；朴素 ±6 字窗口基线 FP=50、召回仅 0.557。
- 120 句人工抽检：规则对人工精确率 0.629、召回 0.933；四组占比偏差
  G1 20.0pp / **G2 33.3pp（最严重，R2 误杀迁移期保留指令）** / G3 16.7pp / G4 26.7pp。
