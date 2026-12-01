# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/cite/` 块编号与渲染位置映射、四组重排实验
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示

## 引用与重排

引用一律写成**块编号**（`Chunk.No`，切分时固定），渲染顺序只由 `hits` 的切片顺序决定。
重排只改顺序，不改编号，所以编号与位置会脱钩；回查必须查 `cite.Map`，不能把编号当位置下标。

- 映射在渲染前用 `cite.Build(display)` 对最终顺序一次扫描建好（O(n)）。
- 被移动的块集合 `M = {b : p(b) != b}`，其大小等于“按编号直查”的错引条数（引用覆盖全部块时）。
- 逐条重建（按块号依次把位移累加到后续槽位）会引入二次错位：未移动的块也会被算错。
  四组实测的二次错引条数为 0 / 1 / 3 / 5，分别对应位移跨度 3 / 4 / 6 / 8。

```
make test
go run ./cmd/goagent demo
go run ./cmd/goagent cite   # 四组重排的错引与人工复核
```
