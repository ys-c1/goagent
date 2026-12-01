# eval/ — 召回配置 × 预算/TopK 引用占比评测

本目录是「评测报告」的可复现实验工程，驱动仓库**真实的**切分 / BM25 召回 / 重排 /
预算裁剪代码（不做 Python 重写），再用 Python 计算引用占比并与人工标注核对。

## 一键复现

```bash
make eval          # 等价于下面两步
go run ./cmd/evalreport                 # 产出 eval/results/runs.json（144 行漏斗）
python3 eval/analyze.py                 # 指标 + 人工核验 + 生成 artifacts/评测报告.md
make test          # 既有 Go 测试 + 新增包编译检查
```

只看切分结果（核对块 ID / token / 文本）：

```bash
go run ./cmd/evalreport -dump-chunks -chunk-size 120 -overlap 24
```

## 目录与数据流

```
eval/data/corpus.json             语料（3 篇中文 KB，切分为 9 块）
eval/data/questions.json          12 个问题 + 人工金块 gold_chunk_ids + 确定性答案模板
eval/data/manual_annotations.json 48 行人工引用占比标注（fusion × 4 组 × 12 题）
internal/evalkit/evalkit.go       评测驱动：调用 chunk/retrieve/prompt 真实链路并记录漏斗
cmd/evalreport/main.go            CLI（参数：-corpus/-questions/-out/-chunk-size/-overlap/-dump-chunks）
eval/analyze.py                   cite_ratio 指标、自动 vs 人工核对、汇总、报告渲染
eval/results/runs.json            144 次运行原始漏斗（候选/重排/TopK/Trim/答案/标记）
eval/results/verification.csv     48 行核对明细（auto/manual/delta/flag）
eval/results/summary.json         组级/配置级汇总 + 预算回放阈值
eval/results/review_sheet.md      逐分句人工标注审阅表
artifacts/评测报告.md             最终报告（由 analyze.py 生成，数字全部来自上述结果）
```

## 实验条件

- 三种召回配置（仅重排权重不同，共享索引与候选池）：
  `bm25`（WBM25=1.0）、`fusion`（WBM25=0.7，仓库默认）、`length`（WBM25=0.0，负面对照）。
- 四组预算 × TopK：`B200_K3`、`B200_K8`、`B800_K3`、`B800_K8`
  （Budget ∈ {200, 800} token，TopK ∈ {3, 8}）。
- 切分固定为 `ChunkSize=120, Overlap=24`（与 `api.DefaultOptions` 一致）。

## 指标口径

`cite_ratio` = 答案中可归因于**预算保留块**的分句字符占比：分句带指向保留块的有效
`[doc#i]` 标记，或与某保留块的 CJK 二元组包含度 ≥ 0.5，即计为引用；引用标记不计入分母。
`cite_ratio = 0` 表示召回对最终答案不可见、等于无效。人工标注为语义口径（忠实转述计引用、
引导语与无支撑断言不计），与自动表面指标的偏差 > 0.10（一成）的行在报告 5.3 列出。

> 说明：仓库 `api.Ask` 不含模型调用，评测用确定性 grounded 应答器替代 LLM
> （金块进入保留集才渲染预置答案，否则拒答），以隔离召回—预算漏斗、保证可复现；
> 接入真实模型后复用同一漏斗记录与指标即可。
