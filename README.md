# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/fieldorder/` 字段顺序审计：按位置 vs 按名字解析的排列错配证明、体积模型、最小保序组与日志核对
- `cmd/goagent/` 命令行演示
- `cmd/fieldparse/` 字段顺序审计 CLI（产物 `parse_log.jsonl` / `reconciliation.json` / `results.json`）
- `docs/field-order-parsing.md` 审计报告（四组字段数 n=4/6/8/12，两种解析器）

```
make test
go run ./cmd/goagent demo
go run ./cmd/fieldparse            # 字段顺序审计表格 + 写出解析日志与核对结果
```
