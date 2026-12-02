# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/align/` 引用错位：整体挂引用 vs 按句对齐、六条对齐规则与四组实验
- `cmd/goagent/` 命令行演示
- `cmd/align-demo/` 引用对齐实验，结果落盘到 `artifacts/align/`

## 引用对齐

引用有两种粒度：整体挂引用（对问题检索一次，整段共用一个引用）与按句引用
（每句单独检索）。前者在答案跨多个片段时必然错位，且错位率随句数上升；后者能
修正，但检索调用数等于句数。完整报告见
[`docs/citation-alignment-report.md`](docs/citation-alignment-report.md)。

```
make test
go run ./cmd/goagent demo
make align   # go run ./cmd/align-demo artifacts/align
```
