# few-shot 示例数 × 格式一致率 × 预算实验

## 要回答的三个问题

1. 单示例只能示范形态、无法约束边界，模型在边界上自由选择 → 证明示例少时格式一致率低，且随示例数增加而上升。
2. 示例占用输入预算，留给真实内容（问题/上下文/输出）的预算被压缩 → 与一致率方向相反。
3. 反解示例数 n 的可用区间，说明区间上界由内容预算决定。

## 设计

- 任务：RAG 知识库问答，目标形态对齐仓库 `stream.ExtractJSON` 的下游期望：
  `{"answer": str, "cite": [str, ...]}`。
- 指令刻意写"软"（`materials.py: INSTRUCTION`）：只说"输出格式参考下面的示例"，
  不写"必须/只能/禁止"，把是否加围栏、解说、字段是否齐全等边界留给模型自选。
- 四组示例数 n ∈ {1, 2, 4, 6}（端点 1 与 6 按需求指定），每组同一批确定性生成的
  100 条问题（`materials.build_questions`，固定种子），单样本单次调用，温度 0.3，
  max_tokens 512，模型 `auto_model/urm`。
- 6 条 few-shot 示例与 25 个知识库事实块均为手写，问题由事实块 × 6 种问法轮转生成，
  约 1/4 样本注入干扰块。
- token 口径与 `internal/chunk/chunk.go` 的 `EstimateTokens` 完全一致
  （CJK 一字一 token，ASCII 四字符一 token），同时记录网关返回的真实 usage。

## 两级判定（`analyze.judge`）

- 严格一致：整条响应去空白后就是裸 JSON，且 `answer` 为 str、`cite` 为 list[str]。
- 下游可解析：按仓库 `ExtractJSON` 的宽松口径（剥围栏、取首个 `{` 到末个 `}`）。
- 失败形态：`fenced_json` / `json_embedded_in_prose` / `unparseable` /
  `schema_field_wrong` / `empty_or_error`。
- 另报输出截断（`stop_reason=max_tokens`）及剔除截断后的条件严格率，
  把"输出预算耗尽"与"格式自由发挥"两个效应分开。

## 人工复核（`human_review.py`）

- 复核规则独立于判定器（不共享 judge 代码），盲复核（不读自动结论）：
  H1 单个裸 JSON 对象；H2 字段恰为 answer(str)+cite(list[str])；
  H3 cite 非空且元素形如 `kb#数字`。
- 每组纳入全部失败样本 + 15 条随机成功样本，逐条比对自动/人工结论，
  输出一致率与占比偏差（百分点）。

## 复现

```bash
python3 -I run_experiment.py     # 原始响应落 raw/n{1,2,4,6}.jsonl，可断点续跑
python3 -I analyze.py            # 一致率/Wilson 区间/预算反解
python3 -I human_review.py       # 独立复核与偏差比对
python3 -I make_report.py        # 生成 ../../artifacts/experiment/report.md 与 summary.csv
```

结果产物在 `artifacts/experiment/`：`analysis.json`、`human_review.json`、
`human_review_summary.json`、`summary.csv`、`report.md`。
