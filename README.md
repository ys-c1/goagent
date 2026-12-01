# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪（含 `TrimCitationAware` 引用优先规则集）
- `internal/cite/` 答案 `[块ID]` 引用解析、计数与悬空核对
- `internal/audit/` 八块/预算六块的四组裁剪方案对照实验（金标准测试）
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示；`cmd/trimlab/` 引用悬空对照实验

```
make test
go run ./cmd/goagent demo
make lab          # 跑四组裁剪方案，产出 artifacts/citation-budget/results.{json,md}
```

引用预算规则与对照结论见 `artifacts/citation-budget/引用悬空分析报告.md`：
裁剪必须先统计答案引用、再用预算；被引块按引用粒度逐条立钉住规则
（规则数 == 引用粒度单元数：块粒度=被引块数，标记粒度=引用标记数），
钉住成本超预算时返回 `ErrBudget`，绝不静默丢弃已引用块。
