# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处；`api/recover.go` 暴露流式断连回滚会话
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、`ParseSSELine`/`ScanSSE` 流扫描、结构化输出抽取
- `internal/recover/` 流式中断回滚：完整段边界文法、单调增长锚点、两版策略（不回滚 / 回滚+锚点续传 / 固定首段错误对照）、蒙特卡洛实验与真实 SSE 探针
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `cmd/streamlab/` 流式回滚对照实验台：全切点唯一性证明、残留半句占比复现（现场 29% 口径）、回滚后首字延迟与重试成功率，报告写入 `artifacts/`

```
make test
make lab
go run ./cmd/goagent demo
go run ./cmd/streamlab                 # 生成 artifacts/stream-rollback-*.{json,md}
go run ./cmd/streamlab --trials 20000 --http-trials 100
```

## 流式中断回滚要点

上游在 `[DONE]` 前断开时，界面不得保留最后一个完整句边界之后的残尾（半句）。
设已接收前缀为 `p`、`B` 为 `p` 中最后一个句末/段落边界的结束偏移，则必须
回滚的片段是 `p[B:]`，回滚后保留 `p[:B]` 作为已显示锚点；重试携带
`ResumeFrom=B` 从锚点往后接。锚点随完整段单调前进，不能固定指向第一段
（否则深断连后重试反复重播前半段）。边界规则、唯一性证明与全部核对指标见
`artifacts/stream-rollback-report.md`（由 `cmd/streamlab` 生成）。
