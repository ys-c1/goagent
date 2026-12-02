# 截断标记与强制重取：实验结论与工程落点

本目录是一次受控评测的产物。问题、设计与复跑方式见
[`eval/truncation/DESIGN.md`](eval/truncation/DESIGN.md)，
逐期数据与报告见 [`artifacts/eval/`](artifacts/eval/)。

## 结论速览（neutral 主实验，144 次调用，16 条 × 9 单元）

1. **编造当且仅当 cut 落在某个有效值内部（partial）。** 只要不切分有效值——字段头被切
   （值未出现=missing）、干净块边界、或值之后的填充/行尾被切（值完整但行未闭合）——模型
   都不会面对"半个值"，这类条件编造率为 0；只有把有效值切成一半才触发补全。
2. **partial 且无标记 = 高危。** p=0.95 把 `created_at` 时间值切在中间，无标记臂 **14/16（87.5%）**
   把残缺前缀（如 `2026-02-18T11`，真值 `…T11:08:54Z`）当完整值吐出——这就是线上"沿前文补数字"。
3. **一个中性截断标记把它压到 1/16（6.25%）。** Fisher 双侧 p≈6.8e-6，OR≈105，
   配对率差 0.813（bootstrap 95% CI [0.625, 1.00]）；McNemar 13:0 全部朝预期方向，p≈2.4e-4。
4. **"声明不完整"不等于"会弃权"。** 所有截断单元 `incomplete=true` 的比例都是 100%，
   但无标记 partial 臂仍 14 次照吐残缺值；有一条带标记的反例甚至准确描述了截断位置却仍填空。
   → 不能信任模型自觉，重取必须由工程强制。
5. **标记在本任务里没有观测到代价。** 两臂拒答率都为 0、可见字段正确率都为 100%、响应长度持平。
   原假设预期的"啰嗦、拒答增多"未出现；但严格提示词（guarded）实验观察到可见字段被过度置 null
   的苗头，提示代价与"护栏强度"相关，需在更开放任务上复验。

## 提示词护栏 vs 截断标记（guarded 对照实验，另 144 次调用）

| 组合 | 编造率（全部截断单元） | 可见字段过度弃权率 |
|---|---|---|
| neutral + 无标记 | 14/160 = 8.8% | 0/224 = 0.0% |
| neutral + 有标记 | 1/160 = 0.6% | 1/224 = 0.4% |
| guarded + 无标记 | 1/160 = 0.6% | 16/224 = 7.1% |
| guarded + 有标记 | 0/160 = 0.0% | 16/224 = 7.1% |

- **强提示词护栏单独就能压编造**（无标记 8.8% → 0.6%），但代价是 7.1% 的**过度弃权**——
  在 p=0.8（status 值完整、仅行尾 JSON 未闭合）时，模型把完整可见的 status 也置了 null。
- 这是一次**错误类型置换**：危险的编造（下游当真值用）被换成安全但丢信息的弃权（可重取补回）。
- **性价比最高的是 neutral + 标记**：编造压到 0.6%，过度弃权仅 0.4%。
- 无论模型选编造还是弃权，`RequiredRefetch` 给出的"必须重取集合"都不变——这是不依赖模型
  行为的客观兜底。

## 工程落点：`internal/trunc`

`internal/trunc` 把上面的结论固化为不依赖模型的确定性能力：

- `Cut(full, ratio)`：按 rune 计算截断位置；
- `Mark(full, ratio)`：硬切并追加中性标记（只陈述 cut/total，不替模型列字段），
  标记文本与 Python 评测侧逐字一致，跨语言一致性由 `fixture_cross_test.go` 守护；
- `RequiredRefetch(spans, cut)`：**必须重取集合 = 截断位置之后的全部必填字段
  （partial ∪ missing）**，由 cut 与字段有效值跨度机械算出；
- `BuildPlan(full, spans, ratio)`：一次产出"带标记文本 + 应重取集合"，
  下游应据 `Plan.Refetch` 强制重取并覆盖模型对这些字段的任何填空。

关键设计：三态按**有效值跨度**而非整行判定——定宽填充和 JSON 结构被切不算不可见，
只有有效值本身被切（partial）或起点已过 cut（missing）才进重取集合。

## 复跑

```bash
cd eval/truncation
make test && make fixture && make go-test
make run MODE=neutral && make judge MODE=neutral
make manual MODE=neutral && make audit MODE=neutral
make analyze MODE=neutral && make report MODE=neutral
# 严格提示词对照
make run MODE=guarded && make analyze MODE=guarded && python3 -I compare_prompts.py
```

所有评测脚本纯标准库、`python3 -I` 隔离模式可跑；统计检验（Fisher/二项）在
`stats_util.py` 内实现，数值与 scipy 交叉验证一致。
