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

## 富文本清洗

工具返回的网页/CMS 富文本被模型逐字引用时会带标签进入答案。`internal/sanitize` 识别
5 类标记（成对标签 / 空元素 / 实体 / 注释 / 脚本块）并以 5 条一一对应的规则清洗，
反复扫描到不动点（删除不会拼出新标记）；`internal/sanitizeaudit` 证明不清洗时
进入率等于富文本来源占比、全量清洗后标记与前端错误均为 0，并量化误删代价
（10 条“像标签的正常内容”改动 8 条）。

结论、四组来源×前端日志对账、规则集合与误删语料见 `artifacts/sanitize/REPORT.md`；
复现 `go run ./cmd/sanitizeaudit`（`-json` 出机读结果）。
