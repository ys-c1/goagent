# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite、三路召回与查询内归一化融合
- `internal/evaldata/` 离线评测用的确定性合成语料与标注查询
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）
- `cmd/goagent/` 命令行演示
- `cmd/eval/` 拼接 vs 归一融合离线对照，中间分数落盘 `artifacts/eval/`
- `cmd/orderstudy/` 路序轮换实验，验证融合名次对路序不变

## 多路召回融合

三路各取前十：`bm25`（词法）、`keyword`（查询词 idf 加权覆盖率，精确）、
`termvec`（idf 加权词项向量余弦，模糊）。

融合规则（`internal/retrieve/fusion.go`）：

1. **先归一、再加权**。三路原始分量纲不同（BM25 无上界、覆盖率在 [0,1]、
   余弦在 [-1,1]），跨路直接相加没有意义；归一化只在「同一查询、同一路」
   候选分布内做 min-max，最强候选恒为 1，全并列时退化为全 0。
2. **归一化按查询内部分布做**，不跨查询比原始分。
3. 名次只由加权融合分决定，与路的拼接顺序无关；并列时按块 ID 做确定性
   tie-break。路间优先级由权重排定（默认 0.5/0.3/0.2），不由顺序排定。
4. 每个候选保留每路 raw/norm/rank，未召回路显式标注缺省，供事后复盘。

```
make test
go run ./cmd/goagent demo
go run ./cmd/eval           # 生成 artifacts/eval/{trace.jsonl,report.json}
go run ./cmd/orderstudy     # 六种路序排列的不变性验证
```
