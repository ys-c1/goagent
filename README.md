# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处（含摘要层：`SegRunes`/`LongRunes`/`ShortSegs`/`LongSegs`/`ToolBudget`）
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/excerpt/` 工具返回体的摘要层：抽取式裁剪、原文分段编号、引用回查核对
- `internal/fetch/` 抓取类工具：整页 HTML 清洗、按长短文阈值装箱
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示

```
make test
go run ./cmd/goagent demo
```
