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

## 工具返回码语义实验室（202 异步受理不能按零/非零判失败）

`internal/toolcode/` 把「每个工具 × 每个返回码」的语义写成显式目录：码 `0` 成功、
`202` 异步受理（动作是轮询，不是失败/重试）、`429/503` 可重试错误（集合
`R={429,503}`，基数 2 等于语义可重试码种数）、`400/403` 不可重试。分类器对未登记码
fail-closed（unknown/escalate），并经 `Catalog.JudgeResult` 接到骨架真实的
`model.Result.Err` 失败通道（`internal/toolcode/wiring_test.go` 走 `tools.Registry`
端到端断言）。

证据实验室 `cmd/codelab` 用固定计数矩阵生成 **四组工具 × 每组两个 = 8 个示例工具**、
每工具 200 次共 **1600 条调用日志**，非零码恰取 **五种** `{202,400,403,429,503}`：

- 零/非零二分下 `202` 全部被误判为失败，**误判率严格等于异步返回占比 180/1600 = 11.25%**；
  四组非零误判次数 G1/G2/G3/G4 = **0/140/40/0**；
- 误判明细 3 条（`export_report/202/偏差 30pp`、`batch_index/202/40pp`、`webhook_send/202/20pp`）；
- 重试账本：二分策略把 180 个异步受理重提 2 次，产生 **360 个重复异步任务**、
  对 141 个永久错误浪费 **282 次重试**；语义契约零误判、零重复，224 条可重试错误全部恢复；
- 语义分类需要 **36 条逐工具语义说明**（8 个零码 + 28 个工具×非零码绑定；全码位上界 48），
  并用假想码 `409` 的登记前后对照量化维护成本。

复现（vet + 全部测试 + 实验室 17 项断言 + 独立 Python 审计 59 项核对）：

```bash
bash artifacts/toolcode_lab/run.sh
# 或分步：make test && make codelab && make audit
```

完整证明与对账见 `artifacts/tool-returncode-202-report.md`，机器底稿在
`artifacts/toolcode_lab/`（`tool_call_log.jsonl`、各 CSV、`sim_result.json`、
`audit.json`、`tables.md`、`run_log.txt`）。
