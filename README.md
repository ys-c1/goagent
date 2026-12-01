# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/cacheplan/` 前缀缓存收益与召回代价的量化：稳定序、可用前缀集合、折点反解
- `internal/report/` 三列收益表与四组切分统计、短板清单
- `cmd/goagent/` 命令行演示

```
make test
go run ./cmd/goagent demo
go run ./cmd/goagent cache
```

`cache` 的口径：容量 K 个块，稳定序取前 P 块作可复用前缀，余下 K-P 槽给动态新块。
复用率 = 前缀引用次数 / 全部引用次数；召回损失以引用覆盖代理，基线为动态热度前 K，
新块挤占与分数漂移无法从聚合计数复原，故损失是偏乐观的下界。
默认判定线「复用 ≥40%、损失 ≤10%」写在 `cacheplan.ReuseFloor` 与 `cacheplan.MaxLoss`。

