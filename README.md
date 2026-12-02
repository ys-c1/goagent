# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/enumval/` 枚举字段校验实验：不校验 / 严格 / 宽松映射三条路径的代价量化
- `cmd/goagent/` 命令行演示

```
make test
go run ./cmd/goagent demo
go run ./cmd/enumlab   # 生成 artifacts/enumval_report.md
```
