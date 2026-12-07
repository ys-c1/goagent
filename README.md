# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排，
以及实体图谱的别名归一化与断链/命中核对。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/graph/` 邻接表多跳遍历、弱连通分量，以及“归一后再入图”的构建闸门
- `internal/alias/` 按语种分表的别名词典、双向解析（正查 + 反查兜底）、查询扩展
- `internal/aliasaudit/` 归一化前后对照核对：断链占比、连通分量、检索命中数
- `data/aliases/` 中英文别名词典分表（最小条目集，附说明）
- `data/kb/` 核对夹具：50 条抽取链接、24 篇文档、14 条查询、金标实体簇
- `cmd/goagent/` 命令行演示
- `cmd/aliasverify/` 归一化核对工具，输出 `artifacts/alias_metrics.json`
  与 `artifacts/alias_report.md`

```
make test            # vet + 全部单测（含 42% 断链与命中提升的回归断言）
make alias-check     # 运行别名归一化核对并重新生成报告
go run ./cmd/goagent demo
go run ./cmd/aliasverify
```

## 别名归一化与核对结论

问题：同一可证明实体的多种写法（如 `幂等键` / `幂等 Key` / `Idempotency-Key`）
被字面建成三个图谱节点，别名不归一导致检索走不到一起；基线 50 条链接中
21 条挂在分裂写法节点上，**断链占比 42%**。

做法：

1. 别名词典按语种分表（`data/aliases/zh.json`、`en.json`），查询永远带语种，
   中英文不混查；两表用跨语种共享 `id` 汇合。
2. 解析双向可查：别名正查（别名→规范实体）未命中时，用规范名反查索引兜底
   （规范名→词条）；关闭兜底的消融显示旗舰三种写法仍落 3 个节点。
3. 图谱只接受归一后的规范实体 ID：`graph.BuildNormalized` 先解析每个端点
   再 `Graph.Add`；同实体别名链接折叠（L44），变体收敛的重复规范边去重（6 条）。
4. `cmd/aliasverify` 同一份夹具上摆开三版图谱与三档检索，结果（由测试锁定）：

| 指标 | 不归一 | 仅正查（无兜底） | 双向归一 |
| --- | --- | --- | --- |
| 断链占比 | **21/50 = 42.0%** | — | **0/50 = 0%** |
| 图谱节点 | 55 | 51 | **33** |
| 弱连通分量 | 7 | 7 | **5** |
| 存储边 | 50 | 50 | 43（折叠 1 + 去重 6） |

检索 gold 块命中（TopK=5，共 52 个 gold 块位）：原始查询 **35** →
同语种双向扩展 **36** → 跨语种共享 ID 扩展 **46**（召回 67.3% → 88.5%）；
例如英文查询 `What does the Idempotency-Key header do` 从 3/6 提升到 5/6，
中文查询 `日志保留多久` 的英文文档从 1/2 提升到 2/2。

完整逐条明细见 `artifacts/alias_report.md`（运行 `make alias-check` 重新生成）。
