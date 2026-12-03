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

## 切分策略

- `internal/chunk.Split`：定长字符窗口 + 重叠 + 句末回退（默认 `ChunkSize=120, Overlap=24`）。
- `internal/chunk.SemanticSplit`：句界对齐装箱；超过目标上限的超长句**整句单独成块并打截断标记**（`Chunk.Oversize/Note`）；超过 `HardMax=480` 才降级到逗号子句对齐，无标点原子才定长硬切并置 `Truncated`。`api.Options.SemanticChunk=true` 开启（`cmd/goagent demo` 已开启）；标记经 `chunk.RenderWithNote` 进入提示词。

切分完整性的数学证明、四组句长（30/120 × 有无长尾）残句实测、`(块长上限 × 边界标记集)` 二维可行域与长尾临界、58 条人工抽查对账，见 `artifacts/audit/REPORT.md`（复现：`python3 -I artifacts/audit/chunk_audit.py`，人工对账：写入 `manual_review.json` 后加 `reconcile` 参数）。

