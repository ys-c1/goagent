# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `cmd/overlap-exp/` 切分窗口/重叠的块数、索引内存与召回实验
- `docs/overlap-experiment.md` 实验说明与可用占比区间

```
make test
go run ./cmd/goagent demo
go run ./cmd/overlap-exp -full   # 窗口/重叠实验，详见 docs/overlap-experiment.md
```
