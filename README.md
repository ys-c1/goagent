# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/freshlab/` 工具结果时效（TTL）实验：无标记复用证明、强制刷新代价、
  TTL 区间反解、四组有效期（10s/60s/300s/600s × 四个库存工具）过期错误计数与调用日志抽查
- `cmd/goagent/` 命令行演示；`cmd/freshlab/` TTL 实验驱动

```
make test
go run ./cmd/goagent demo

# 时效实验一键复现（测试 + 确定性仿真 + 日志独立审计 + 四张图）
make analysis
# 或分步：
go run ./cmd/freshlab -out artifacts/ttl-data
python3 -I scripts/audit_call_logs.py --data artifacts/ttl-data
python3 scripts/plot_ttl_curves.py --data artifacts/ttl-data --out artifacts/ttl-charts
```

时效实验的结论、形式化推导、四组对账表与超期清单见
`artifacts/tool-freshness-ttl-report.md`（镜像于 `docs/tool-freshness-ttl-report.md`）。
所有数字由固定种子 `20261203` 的确定性仿真产生，数据在 `artifacts/ttl-data/`，
图在 `artifacts/ttl-charts/`，终端留档 `artifacts/ttl-run-output.txt`。
