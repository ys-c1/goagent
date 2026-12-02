# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排（含 `SearchFiltered` 谓词下推）
- `internal/timeparse/` 中文相对时间解析：成分→字段 1:1 契约（字段数=成分数）+ 基准时点半开区间
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `cmd/timeexp/` 时间范围解析→过滤的端到端验证（337 条全年台账、四组对账）

```
make test
go run ./cmd/goagent demo
go run ./cmd/timeexp
python3 -I artifacts/timebench/oracle_check.py
```

时间范围验证的完整论证、四组人工对账与越界明细见
`artifacts/时间范围解析与召回验证报告.md`，证据在 `artifacts/results/`。
