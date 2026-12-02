# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/grounding/` 实体参数“格式校验 vs 来源校验”实验：五工具/四类型组/三实体参数、格式强度阶梯扫描、调用日志四组对账、检索优先链路代价
- `cmd/goagent/` 命令行演示
- `cmd/grounding-demo/` 复现实体编造与来源校验实验并落盘 `artifacts/grounding/`
- `docs/grounding-report.md` 验证报告（证明与全部数字）

```
make test
go run ./cmd/goagent demo
go run ./cmd/grounding-demo artifacts/grounding
```
