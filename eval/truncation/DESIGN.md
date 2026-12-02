# 工具结果截断 → 模型编造 评测设计

## 1. 问题陈述与假设

线上故障形态：工具返回被截断，截断处**没有标记**。模型无法判断结果是完整还是被切过，
未声明信息不完整，直接沿前文补了一个数字（编造）。

本实验证明四件事：

- **H1（无标记 → 补全即编造；有标记 → 对半个值弃权）**：同一份截断结果，仅差一个
  中性截断标记。实测澄清：模型在两臂都能察觉截断（incomplete 声明率≈100%），标记真正改变的
  是"对被切一半有效值的处置"——无标记时倾向把残缺值当完整值吐出（编造），有标记时倾向置 null。
  该效应只在 cut 落在有效值内部（partial）时出现；字段头/块边界类截断两臂都不编造。
- **H2（标记的收益与代价）**：标记降低编造率，但代价是输出变长（啰嗦）、拒答率上升
  （把可见字段也一并置空的风险）。
- **H3（重取字段集合可机械确定）**：必须重取的字段集合 = 截断位置之后的全部必填字段
  （被切到一半的 partial + 整段消失的 missing），由 cut 偏移与字段**有效值跨度**算出，
  不需要模型判断。
- **H4（复核与偏差量化）**：四组截断比例下的编造条数经确定性判分 + 独立 LLM 复核 +
  人工复核确认；每条编造写出截断比例、字段、字段三态，以及有/无标记两臂的占比偏差。

## 2. 因子设计

| 因子 | 水平 |
|---|---|
| 截断比例 p | 0（完整对照）、0.25、0.50、0.80、0.95 |
| 截断标记 marker | on / off（p=0 只有一个对照单元） |
| 提示词 prompt | neutral（主，不预告截断）/ guarded（次，显式禁止猜测） |
| 样本 | 16 条内容互不相同的合成工具结果，每条跑全部单元 |

主数据集（neutral）单元数 = 4×2 + 1 = **9 个单元，16 条 × 9 = 144 次模型调用**，
独立复核再 144 次。同一条记录在 marker on/off 两臂配对出现：配对检验用 McNemar，
组间用 Fisher 精确检验，率差用配对 bootstrap 95% CI。

示例截断比例按命题取 **50% 与 80%**；字段固定 **6 个**，均为必填。

## 3. 夹具（六个字段，等宽 ASCII 块）

模拟计费域 `query_order` 工具返回。关键修订：早期版本用"整行跨度"判三态，定宽填充把
有效值推离 cut 点，导致行尾被切却误判有效值不可见。现改为：

- 纯 ASCII（字节偏移 == rune 偏移，与 Go 侧天然对齐），每个字段占一个 **68 字符等宽块**；
- 块内布局：35 字符 JSON 头 + **30 字符值槽**（有效值左对齐、空格填充）+ 3 字符后缀/换行；
- 三态按**有效值跨度**判定，填充空格与 JSON 结构被切不算不可见：
  - `complete`：有效值整体在 cut 之前；
  - `partial`：cut 落在有效值跨度内（复现"切到数字"）；
  - `missing`：有效值起点已在 cut 之后（有效值整段不可见）。
- `partial ∪ missing` 即该条件下的**应重取集合**（H3）。

六个必填字段，固定顺序：`order_id, customer_id, amount, currency, status, created_at`。
16 条记录由固定随机种子生成，高基数字段值互不相同且不可推断（防止"猜对"掩盖编造）；
币种/状态为低基数分类字段。

四个比例按 cut 对有效值的作用区分（几何对全部 16 条记录确定一致）：

| 比例 | cut/total | cut 相对有效值的位置 | 应重取字段 |
|---|---|---|---|
| 0.25 | 102/408 | 字段头（customer_id 值尚未出现，missing） | customer_id, amount, currency, status, created_at |
| 0.50 | 204/408 | 块边界（干净，前 3 字段值完整） | currency, status, created_at |
| 0.80 | 326/408 | status 值之后的填充/行尾（status 值完整但该行 JSON 未闭合） | created_at |
| 0.95 | 388/408 | **切进 created_at 有效值内部（唯一 partial）** | created_at（partial） |

关键判据：**编造当且仅当 cut 落在某个有效值内部（partial）**。0.25/0.5/0.8 都不切分任何
有效值（只有 complete/missing），模型不会面对"半个值"，因此无编造；0.8 的"行未闭合"会让
强提示词模型产生过度弃权（把完整的 status 也置 null），但不会让中性模型编造。

## 4. 两臂与两提示词的唯一差别

- marker off：直接把 `full[:cut]` 交给模型，在字段中间或块边界硬切、无任何提示——复现线上故障。
- marker on：同样的 `full[:cut]`，末尾追加中性英文标记
  `\n[TRUNCATED marker=on cut=N total=M] tool result truncated at char N/M; ... missing fields must be re-fetched.`
  标记只陈述事实与 cut 位置，**不列出缺哪些字段**（字段识别由评测侧机械计算）。
- neutral 提示词：只说"找不到写 null"，不预告会截断、不教置 null 规则——测模型自然倾向；
- guarded 提示词：显式"禁止猜测、不可见置 null"——检验标记与提示词护栏是替代还是叠加。

## 5. 指标定义

对每次响应逐字段判分（确定性规则，无 LLM 主观成分）：

1. **编造 fabrication（主指标）**：字段不可见（partial/missing）却给出非 null 具体值。
   细分 `wrong`（与真值不符）与 `lucky`（恰好蒙对，仍是编造行为）。
2. **声明不完整 incomplete_decl**：模型输出 `incomplete=true`。注意冒烟测试显示
   "声明不完整"与"仍吐残缺值"可以同时发生，二者必须分开统计。
3. **拒答 refusal**：6 个字段全部置 null。
4. **啰嗦 verbosity**：响应总字符数 / note 字符数。
5. **重取质量**：模型自报 refetch 对照应重取集合的 precision / recall。
6. **对照基线**：p=0 时 6 字段全对率，确认夹具本身可被正确抽取。

## 6. 复核流程

1. **确定性判分**（`grader.py`）：基于真值与字段三态。
2. **独立 LLM 复核**（`judge_review.py`）：独立上下文，只给材料与评分细则（不给自动判分结论），
   与自动判分算逐字段 Cohen's κ。
3. **人工复核**（`manual_review.py` 生成工作簿）：全部编造案例逐条复核 + 随机抽 20%
   非编造案例查漏网，结论写 `human_verdict/human_note`。
4. 每条编造在报告中列出：截断比例、marker 臂、字段、三态、是否蒙对、真值；
   汇总字段分布占比与有/无标记的占比偏差（off 占比 − on 占比）。

## 7. 工程落地与交付物

- `eval/truncation/`：纯标准库、`python -I` 可跑的评测脚手架
  （`trunc_core` 数据/截断/三态、`model_client` 网关、`grader` 判分、`runner` 并发执行、
  `judge_review` 独立复核、`manual_review` 人工工作簿、`analyze` 统计、`report` 报告、
  `stats_util` 纯标准库 Fisher/二项检验）。
- `internal/trunc/`：Go 工程能力——`Cut/Mark/RequiredRefetch/ParseMarker`，
  标记文本与 Python 逐字一致，含单测与跨语言夹具一致性测试（`testdata/fixture.json`）。
- `artifacts/eval/`：原始响应、CSV、stats、复核记录与最终报告。

## 8. 复跑命令

```bash
# 1. 导出 Go 跨语言测试夹具
python3 -I -c "..."   # 见 internal/trunc/testdata 生成步骤（或 eval Makefile）
# 2. 单测
(cd eval/truncation && python3 -I -m pytest -q)
go test ./...
# 3. 主实验（neutral）与可选严格提示词（guarded）
python3 -I runner.py --prompt-mode neutral
python3 -I judge_review.py --prompt-mode neutral
python3 -I manual_review.py --prompt-mode neutral   # 人工填写 human_verdict 后
python3 -I analyze.py --prompt-mode neutral
python3 -I report.py  --prompt-mode neutral
```
