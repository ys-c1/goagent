# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取、按段缓冲（`Segmenter`）
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `cmd/segmentdemo/` 答案段/工具段分段缓冲对照演示

## 流式分段缓冲

`stream.Segmenter` 解决工具结果插进答案句中间的问题，四条不变量：

1. 答案增量先进缓冲，不与工具结果混在同一段；
2. 工具结果只在段边界落地——插入前先冲掉答案缓冲，句中到达会被推迟；
3. 答案缓冲有上限 `answerCap`，触顶强制冲段（句子跨段但不断裂）；
4. 工具结果有上限 `toolCap`，超限先走 `Summarizer` 摘要再插入，不整段塞入。

每段带独立类型标记（`answer` / `tool`，工具段另带 `status` 与 `truncated`），
`RenderMarked` 输出 `<<<ANSWER>>>` / `<<<TOOL>>>` 标签，前端按标签分流渲染。
`MeasureFlat` 与 `MeasureSegmented` 用同一批事件分别统计不分段与分段的断句次数。

```
make test
go run ./cmd/goagent demo
go run ./cmd/segmentdemo          # 生成 artifacts/segment-report.md
```
