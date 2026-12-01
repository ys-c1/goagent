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

## 评测报告（召回配置 × 预算/TopK 引用占比）

`make eval` 会用 `cmd/evalreport` 驱动上述真实链路，横向比较三种召回配置
（纯 BM25 / 默认 BM25+长度融合 / 长度先验对照），并在预算 {200,800} token × TopK {3,8}
四组条件下计算「命中块在答案里的引用占比」、与 `eval/data/manual_annotations.json`
人工标注逐项核对，生成 **`artifacts/评测报告.md`**。

- 评测工程与口径：`eval/README.md`
- 原始漏斗结果：`eval/results/runs.json`（144 次运行）、`eval/results/verification.csv`
- 核心结论：低引用占比有「没命中」与「预算裁剪」两类成因，分诊必须先查预算边界再查召回；
  偏差超一成的核对行（预算/TopK/偏差）在报告 5.3 列出。
