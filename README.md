# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认、`RegisterSchema` 字段级容错）
- `internal/param/` 逐字段严格/宽松参数解析（字符串数字等受控归一化，有损转换标记）
- `cmd/goagent/` 命令行演示
- `cmd/tolerancecampaign/` 四工具·八字段容错 Campaign（确定性种子，产出调用日志）
- `analysis/audit.py`、`analysis/make_figure.py` 日志逐条核对、前缀最优证明计算与出图
- `artifacts/tolerance/` 调用日志、核对表、审计 JSON、证据图与分析报告

```
make test          # go vet + go test（含 param/tools 容错测试）
make reproduce     # 重跑 Campaign -> 独立核对/分析 -> 出图
# 或分步：make campaign && make audit && make figure
```

容错专题报告（含前缀严格最优的完整证明、边界反解、线性增长与“一个格”精度条件、
四组字段失败次数逐条核对）见 `artifacts/tolerance/parameter_tolerance_report.md`。

```
go run ./cmd/goagent demo
```
