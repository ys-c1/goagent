# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/dedup/` 字符二元组 Dice 重叠率 + 阈值并查集聚类，治理检索结果同段重复三遍
- `cmd/goagent/` 命令行演示
- `cmd/dedupdemo/` 结算单近重复阈值 0.6/0.7/0.9 决策演示
- `analysis/` 阈值实验脚本与人工标注基准（`python3 analysis/run_experiment.py`）

```
make test
go run ./cmd/goagent demo
go run ./cmd/dedupdemo
python3 analysis/run_experiment.py
```

近重复去重挂在 `api.Ask` 的重排之后、TopK 截断之前，参数为 `Options.DedupThreshold`
（默认 0.70，0 关闭）。阈值权衡（调高漏改写、调低误删互补）的完整分析见
`artifacts/近重复去重阈值分析报告.md`，逐对核对台账在 `artifacts/experiment/`。
