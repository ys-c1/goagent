# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示

```
make test
go run ./cmd/goagent demo
```

## 示例脱敏实验（prompt 示例防事实抄袭）

`experiments/example-leakage/` 是「格式示例数字被模型当事实抄入真实回答」的
对照实验：3 条示例 × 6 个可误当事实字段 × 四组写法（写实近距 / 写实远距 /
全占位符 / 占位符+格式契约），含真实网关 59 次调用与 576 试验受控机制实验、
抄袭溯源检测、统计检验、人工复核记录与图表。

- 实验报告：`experiments/example-leakage/REPORT.md`
- 可落地脱敏模板：`experiments/example-leakage/final_masked_examples.md`
- 脱敏字段集合政策（M=6）：`docs/example-number-masking.md`
- 复现：`cd experiments/example-leakage && python3 controlled.py --sensitivity && python3 analyze.py --input out/controlled/runs.jsonl --tag controlled`
