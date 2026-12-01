# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/numcn/` 中文数量词归一（十百千万亿规则集）与「先归一后抽取」对照实验
- `cmd/goagent/` 命令行演示
- `cmd/numcndemo/` 中文数量表述归一演示（八种百/万示例与占比偏差）
- `docs/cn-numeral-normalization.md` 中文数量词混排归一分析：顺序证明、规则集（条数=数量词种类数）、四组 32 条人工复核核对

```
make test
go run ./cmd/goagent demo
go run ./cmd/numcndemo
```
