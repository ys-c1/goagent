# 结算单近重复阈值实验（可复现分析）

本目录是《结算单近重复去重阈值分析报告》的数据与脚本侧：

- `dedup_metric.py`：字符重叠率度量（归一化 + 相邻字符二元组多重集 Dice），
  与 Go 包 `internal/dedup` 严格同构；`run_experiment.py` 会把全部标注对的
  重叠率写入 `internal/dedup/testdata/overlap_cases.json`，
  由 `go test ./internal/dedup` 的 `TestOverlapCrossCheckPython` 逐对互验。
- `corpus_data.py`：人工编写并逐条标注的结算单块基准（78 块 / 三档模板化
  ρ=0.35、0.60、0.85；45 个标注单元；39 个 curated 对 = 27 真重复 + 12 互补）。
- `run_experiment.py`：组装语料 → 全块对台账 → 四组阈值（0.60/0.70/0.80/0.90）
  与 0.30–0.985 网格的并查集聚类评估 → 搭配区间 → CSV/JSON/Markdown/两张图。

## 复现

```bash
# 分析侧（Python 3.10+，需 matplotlib/pandas 仅用于环境校验；脚本本身只需 matplotlib）
python3 analysis/run_experiment.py

# 工程侧（Go 1.21+）：度量/聚类/API 接线/演示测试 + 双实现互验
make test
go run ./cmd/dedupdemo
```

产物落在 `artifacts/experiment/`：

| 文件 | 内容 |
|---|---|
| `blocks.json` / `annotations.csv` | 78 个块的文本、档、单元、角色与人工标注归属 |
| `pair_ledger.csv` | 三档共 975 个档内块对的重叠率与四阈值 edge/cluster 判定（逐个验台账） |
| `threshold_eval.csv` | 四组阈值 × 池化/分档的计数与占比偏差 |
| `threshold_sweep_full.csv` | 0.30–0.985 全网格指标（误差曲线数据源） |
| `summary.json` | 全部关键数字（报告引用的唯一数据源） |
| `results_tables.md` | 自动生成的三张结果表 |
| `fig_distribution.png` | 三档重叠率分布 + 阈值线 + 搭配区间阴影 |
| `fig_curves_interval.png` | 漏删/误删曲线 + 搭配区间条 |
| `go_dedup_demo.txt` | `go run ./cmd/dedupdemo` 的存档输出 |
| `overlap_cases_copy.json` | Go 互验用例副本（正本在 `internal/dedup/testdata/`） |

> 说明：仓库初始只有 RAG 骨架、没有真实结算单语料，因此基准是一套**人工撰写、
> 标签由单元归属显式给出的受控语料**，用于把阈值权衡做成可逐个核对的实验；
> 度量实现与 Go 生产代码双语言互验一致。
