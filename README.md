# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `eval/` 评测集治理：参考答案封存、划分键用户维度唯一闸门、场景分桶指标、四键泄漏审计
- `cmd/evalaudit/` 2000 条/200 用户示例的四组划分键对照（`make eval`）

```
make test
go run ./cmd/goagent demo
make eval          # 评测治理四键对照，产物在 artifacts/eval/
```

评测划分治理的完整论证、划分键可用集合反解与虚高对照数字见
[`docs/eval-split-governance.md`](docs/eval-split-governance.md)，
包级说明与真实数据接入方式见 [`eval/README.md`](eval/README.md)。
