# 过度概括与限定语位置实验（goagent RAG 骨架评测）

复现任务：产品文档把“机型适用范围”的限定放在正文后半段，RAG 答案只读到宽泛结论段，
就给出“所有机型都支持”的过度概括。本目录用**受控语料 + 真实 goagent 检索链路 + 真实模型调用**
回答四个问题：

1. 过度概括率是否与限定语位置有关（越靠后越易被忽略）？
2. 要求“标注适用范围”能否压住错误？代价（变长、边界需模型自判）是什么？
3. 定义与“可用限定手段”一一对应的概括强度约束集（约束数 = 限定手段数 = 6）是否有效？
4. 四组文档结构各自的过度概括条数 + 人工复核抽检；每条错误写出结构、违反约束与占比偏差。

## 规模与设计

- **示例文档 50 篇**：50 个中文产品帮助文档（12 个功能主题轮转，每组覆盖全部主题），
  固定随机种子 `20261206` 生成，可逐字复现。
- **机型 30 个**：A 旗舰/主流 10 款、B 中端 8 款、C 长尾/旧款 12 款；
  每款带设计权重（销量加权覆盖率用，权重为公开销量量级的示意赋值）。
- **四组文档结构**（每组 12/13/13/12 篇），权威“范围核心块”的数量口径句位置 `qpos_core`：
  - `S1 前置限定型`：范围在开篇“结论与适用范围”节，qpos≈0.06；
  - `S2 文中限定型`：范围在中部“兼容机型范围”节，qpos≈0.42；
  - `S3 尾段限定型`：开篇是宽泛“结论”段，范围在正文后半段，qpos≈0.74（**任务锚点结构**）；
  - `S4 附录表格型`：唯一精确范围是文末 30 行对照表，数量口径在表末，qpos≈0.95。
- **六类限定手段 M1–M6**（枚举名单 / 分级归类 / 数量比例 / 条件 / 排他例外 / 锚点），
  每篇至少使用 M1/M2/M3/M5；M4 覆盖 29 篇、M6 覆盖 26 篇（S4 全含 M6）。
  **概括强度约束 C1–C6 与 M1–M6 一一对应**（见 `data/policy.json`）。
- **三个回答条件**（同一文档、同一检索链路、同一问题
  `“<功能>支持哪些机型？是不是所有机型都支持？”`，temperature=0.2）：
  - `base`：仓库 `cmd/goagent/main.go` 同款模板（仅“结论+标注引用”）；
  - `annot`：追加“开头必须标注适用范围边界”的要求（不给分类约束，边界模型自判）；
  - `constraints`：给出 C1–C6 约束集并要求末尾输出 `[[SCOPE]]{...}[[/SCOPE]]` 结构化自检块。
- **自然问题轨（50 次额外调用）**：主实验问题含全称诱导从句；另对 50 篇各跑一次
  仅含 `“<功能>支持哪些机型？”` 的自然提问（base 模板、同一 RAG 链路），忠实复刻任务锚点场景的
  原始提问，观察无诱导下模型是否主动过度概括。
- 配对位置探针：每组前 5 篇（共 20 场景）各生成 early/mid/late 三个变体——
  内容块集合完全相同、范围块逐字相同、总长度相同，仅移动范围块位置
  （实测 qpos 均值 0.12 / 0.50 / 0.75， bands 不重叠）；每个变体分别走
  `rag`（真实 goagent 链路）与 `full`（整篇文档直接作为上下文）两种模式，共 120 次调用。
- 总模型生成调用：50×3 + 50（自然轨）+ 20×3×2 = **320**；LLM 裁判对全部记录做独立 rubric 判定。
  生成器为 SSE 流式聚合，支持 `--resume` 按 key 去重与多趟补齐（见 `run_generation_loop.sh`）。

## 被测链路（真实代码，不是另写的简化版）

`study/runner/main.go` 是同 module `goagent` 下的 `package main`，直接调用：

- `api.Ask` → `internal/chunk.Split`（窗口 120 字、重叠 24、句末回退）、
  `internal/retrieve`（CJK 二元分词 + BM25-lite + 长度惩罚重排，TopK=3、候选 TopK×2）、
  `internal/prompt.Trim`（预算 400 token、按重排优先级）、`prompt.Build`（`{{context}}/{{question}}` 槽位）；
- 随后用 `net/http` 调 Anthropic 兼容网关（`ANTHROPIC_BASE_URL`，模型 `auto_model/urm`），
  记录完整 prompt、全部 6 个候选块分数/保留状态、回答、token 用量、延迟与重试。

默认 `api.DefaultOptions()` 即仓库出厂参数。原始记录在 `data/raw_answers.jsonl`（每行一个 job，
key=`doc|phase|condition|mode|variant`，支持 `--resume` 按成功 key 去重）。

## 标注与统计

- `judge.py`：① 确定性规则标注（全称话术+否定窗口、30 机型别名匹配与小句/枚举极性、
  声称数量、占比）；② LLM 裁判（ground-truth 名单 + 严格 rubric，输出 JSON：
  是否过度概括、claim 类型、错误纳入机型、违反约束、置信度），断点续跑。
- `analyze.py`：合并规则/裁判/**人工裁决**三类标签；产出
  四组条数表、qpos logistic/OR + bootstrap CI + Spearman 置换检验、检索中介交叉表、
  三条件配对 McNemar 与长度 bootstrap CI、探针配对检验、标注一致性（kappa/混淆矩阵）、
  错误台账（结构/约束/占比偏差）、`summary.json` 与 `report_tables.md`。
- 人工复核：`manual_pack.py` 生成 50 篇基线全检包 + 36 条分层抽检包；
  裁决写入 `out/manual_verdicts_filled.csv` 后重跑 analyze/charts。
- `charts.py`：6 张图（`out/figs/`），配色经 dataviz 校验脚本验证、Noto Sans CJK 渲染。

## 文件地图

```
study/
  build_corpus.py        语料/手段/约束/模板生成（纯标准库，种子固定）
  runner/main.go         Go 实验器（驱动 goagent 真实链路 + 模型调用 + 断点续跑）
  judge.py               规则标注 + LLM 裁判
  manual_pack.py         人工复核包与抽样索引
  analyze.py             统计、检验、台账、report_tables.md
  charts.py              配图（用带 matplotlib 的解释器运行）
  run_study.sh           端到端复现入口
  data/                  corpus.json / models.json / policy.json / raw_answers.jsonl / judgments.jsonl ...
  out/                   labeled.csv、各统计表、summary.json、error_ledger.csv、人工复核包、figs/
  REPORT.md              最终研究报告（结论与数字）
```

## 复现

```bash
make test                      # 仓库原有 Go 测试保持通过
bash study/run_study.sh        # 全流程（需要网关环境变量；可断点续跑）
# 仅重算分析/图表（数据已在 data/ 与 out/）：
python3 -I study/analyze.py
/tmp/chartvenv/bin/python -I study/charts.py
```

## 局限（诚实声明）

- 语料是**受控合成文档**：30 机型宇宙与每篇真实支持集由生成器确定，优点是边界与占比偏差
  精确可算、位置操纵可配对；与真实线上文档的措辞分布存在差距。
- 模型为网关路由的 `auto_model/urm`（具体底层模型由网关决定），单次运行、temperature=0.2，
  未做多次重复采样；统计不确定性以文档/场景为单位的 bootstrap 与置换检验刻画。
- LLM 裁判与被测模型同端点，存在同源偏差；因此头条四组数字以**人工逐条裁决**为准，
  规则与裁判仅作交叉验证，并报告一致性。
- 权重为示意赋值；“占比偏差”的主口径是精确的**条数比例偏差**，加权偏差为辅助口径。
