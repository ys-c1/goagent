# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认、依赖并行）
- `cmd/goagent/` 命令行演示

## 工具依赖并行

`Tool` 通过 `Deps []Dep` 声明前置，每条依赖带 `Require` 精确版本；
`BuildPlan` 在加载期完成全部校验并编译成 `Plan`：

- **并行度上界 = 最大独立集**：由 Dilworth 定理归约为最小链划分，
  用传递闭包 + 二分图最大匹配（Kuhn）求出，`Plan.Width()` 即上界，
  `Plan.ParallelismRange()` 返回取值范围 `[1, Width]`（空计划为 `[0,0]`）。
- **环检测**：Kahn 分层后未消化的节点即在环上；有环不报错，
  `slog.Warn` 加载期告警，`RunDAG` 自动退回注册顺序串行。
- **版本固定**：依赖的 `Require` 与实际 `Version` 精确比对，
  漂移或未固定直接 `ErrBadOption` 拒绝加载，工具升级无法悄悄改拓扑；
  `Plan.Fingerprint()` 对“节点@版本 + 边集合”做 SHA-256，可与锁文件比对。
- **执行**：无环走单调度器 + worker goroutine（信号量限并发，
  拓扑状态单线程读写、无锁无竞争），上游失败/被否决则后继连带跳过；
  有环走原 `Orchestrate` 串行语义。
- **核算**：`SimSerial` / `SimDAG` 用虚拟时钟（不起 goroutine、不 sleep）
  精确推算两端 makespan、峰值并发与调用数，`RunStats` 给出实跑观测。

```
make test
go run ./cmd/goagent demo
```
