# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/poolmodel/` 故障树台账对账 + 连接池持有时间仿真（Little 定律/时长扫描/改造对照）
- `cmd/goagent/` 命令行演示
- `cmd/poolmodel/` 连接层复盘分析器：`make model` 生成 `docs/postmortems/data/` 下 CSV/JSON
- `docs/postmortems/` 故障复盘归档库：按**连接层 / 应用层 / 依赖层**三条主线归档（不按服务名）

```
make test
make model
go run ./cmd/goagent demo
```

## 故障复盘归档（三主线）

最近十次故障统计：连接层 5 起（50%，其中池耗尽 4 起、占连接层 80%）、应用层 3 起（30%）、依赖层 2 起（20%）。
池耗尽与事务时长同向变化（仿真 Pearson 0.933，Little 定律 `L=λT`），首要修复是把远程调用移出事务；
对照仿真中该改造使连接平均持有 1020ms→120ms（−88%）、池耗尽超时 44→0，规划目标为池耗尽主线占比 50%→20%。

- 归档规范与索引：[`docs/postmortems/README.md`](docs/postmortems/README.md)
- 本次主报告：[`docs/postmortems/connection/2026-12-06-pool-exhaustion-tx-remote.md`](docs/postmortems/connection/2026-12-06-pool-exhaustion-tx-remote.md)
- 三层故障树目录：[连接层](docs/postmortems/connection/README.md) · [应用层](docs/postmortems/application/README.md) · [依赖层](docs/postmortems/dependency/README.md)

修复顺序：连接层 → 应用层 → 依赖层。
