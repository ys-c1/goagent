# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `internal/numeric/` 正文/表格数值抽取、按字段自洽校验与统一核对改写
- `internal/audit/` 四组数值个数的分叉语料、理论公式、多种子扫描与人工抽检
- `cmd/goagent/` 命令行演示；`cmd/audit/`、`cmd/numverify/`、`cmd/numcheck/` 证据链与人工复核
- `analysis/verify.py` 独立逐条核对
- `artifacts/audit/` 审计报告、分叉明细、题面示例与字段探针

```
make test
go run ./cmd/goagent demo
```

## 数值分叉审计（正文与表格分头生成）

`artifacts/audit/REPORT.md` 是完整报告：证明正文与表格分别生成时数值必然分叉、分叉率随数值出现次数单调上升
（理论 `1-(1-p)^(k/2)`，四组 k=8/16/32/64 实测 8/21/34/66 条，20 种子均值与理论偏差 ≤1.2 个百分点、r=0.994）；
证明统一核对（扫描 + 对齐 + 复检）把四组分叉全部清零、单份多 +2~+95 µs；
并用探针确定自洽校验字段集合恰为正文与表格都出现数值的 4 个字段（增长、份额、留存、超时）。

```
make audit      # 生成 artifacts/audit/ 下的报告、明细与示例
make review     # 导出并回填人工复核抽检清单（20 条）
make verify     # Python 独立重算，全部通过才成功
make reproduce  # test + audit + review + verify
```
