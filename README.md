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

## 意图过滤召回对照实验

验证「无意图检索在定义/步骤间摇摆、摇摆率随文档同质度上升」与「先分类则分类错全错」，
含 80 篇文档 / 320 块 / 240 问的可复现实验、错召画像与可视化仪表盘，详见
[`docs/intent-filter-experiment.md`](docs/intent-filter-experiment.md)。

```
make report   # 跑实验并生成 artifacts/exp/dashboard.html
```
