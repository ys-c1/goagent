# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示

```
make test
go run ./cmd/goagent demo
```

## 无实词查询兜底实验

`make experiment` 一键复现“怎么办”类零实词查询的随机等价证明、反问澄清恢复实测、
四层兜底策略集（|F|=4=澄清方式数）与四组问句空召回率的人工标注比对
（100 篇文档、T1–T4 各 25 条 + C0 对照 25 条）。
报告：`artifacts/report.md`；装置与数据：`experiments/README.md`；
策略/路由实现：`internal/fallback/`；评测驱动：`cmd/evalrecall/`。
