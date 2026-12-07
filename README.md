# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处；`NewTimeIndex` / `AskRange` 是带时间过滤的入口
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/timeidx/` 按发布时间月分片，时间过滤在打分前完成；`Store.RebuildMonths` 按月重建
- `internal/timelab/` 时间索引实验：无时间基线 / 事后过滤 / 索引层过滤的精度、越界与体积对照
- `cmd/goagent/` 命令行演示；`cmd/timelab/` 实验驱动

```
make test
make analysis          # 测试 + 确定性仿真 + 两个独立 Python 审计
go run ./cmd/goagent demo
go run ./cmd/timelab   # 只跑实验、打印主表
```

时间字段的结论、索引集合判定、体积差值与分片粒度反解见
`docs/time-index-report.md`（镜像于 `artifacts/` 的数据在 `artifacts/timedata/`）。
实验用固定种子 `20261208` 的确定性语料，`summary.json` / `per_question.json` /
`run-output.txt` / `audit.txt` 可逐位复现。
