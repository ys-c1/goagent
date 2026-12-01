# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/scheduler/` 工具读写标注、必须串行对反解、按并行度调度与读旧值取证
- `cmd/goagent/` 命令行演示
- `cmd/analyze/` 导出串行对集合与并行度上界（`artifacts/analysis.json`）
- `cmd/bench/` 两种调度器 × 四档并行度压测（`artifacts/bench.json`）

```
make test
go run ./cmd/goagent demo
make analyze   # 写 artifacts/analysis.json
make bench     # 写 artifacts/bench.json
```
