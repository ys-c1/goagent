# 无实词查询兜底实验（experiments/）

本目录是 `artifacts/report.md` 的实验装置与数据。全部数字由仓库真实检索链路
（`internal/chunk` 窗口切分 + `internal/retrieve` BM25-lite + `internal/fallback` 路由）
跑出，不使用任何模拟检索结果。

## 一键复现

```bash
make experiment        # 等价于下面三步
# 或分步：
python3 experiments/build_dataset.py   # 生成 data/corpus.json(100 篇) 与 data/queries.json(125 条)
go run ./cmd/evalrecall               # 产出 artifacts/eval/*.json|jsonl
python3 artifacts/analysis.py         # 产出 artifacts/tables/* 与 artifacts/figures/*.png
make test                             # go vet + 全部单测（含 internal/fallback）
```

固定随机种子 `20261203`，随机零假设 2000 次；Go 1.26、Python 3.14（仅需 numpy/scipy/matplotlib）。

## 数据

- `data/corpus.json`：**恰好 100 篇**虚构企业协同 SaaS「云枢协作平台」客服文档，
  10 个类目各 10 篇（账号登录、订阅计费、发票报销、数据报表、文档、在线表格、
  视频会议、权限组织、消息通知、移动端与开放集成）。标题为真实客服中心常见的
  FAQ 疑问式（`title` 字段；原始标题保留在 `title_original`），正文含菜单路径、
  数值与术语，保证规范问法可被 BM25 定位。
- `data/queries.json`：**125 条情景问句**，每条形如
  `{qid, type, utterance, scenario, history_user, clarified, gold, human{...}}`：
  - `T1` 零实词泛问 ×25（“怎么办/咋整啊/在吗/急…”），每条配隐藏意图情景与 gold；
  - `T2` 指代省略 ×25（含 `history_user` 上一轮发言，当前句含“这个/它/那/刚才”）；
  - `T3` 同义词表鸿沟 ×25（口语说法 vs 文档术语，如“一模一样的行删掉” vs “删除重复项”）；
  - `T4` 领域外超纲 ×25（天气/烹饪/编程/其他产品，gold 为空，含 10 条领域诱饵句）；
  - `C0` 规范实词对照 ×25（书面规范问法，阳性对照，不计入四组）。
- `data/annotations_lead.json`：主标注员（分析者）按书面 rubric 完成的人工标注
  （gold qrels、`has_relevant`、`locatable_raw`、`needs_fallback`、首选策略 S1-S4）。
- `data/annotate_input.json`：给独立标注代理的盲标输入（不含答案）；
  独立结果写入 `artifacts/eval/annotation_second.json`，由 `artifacts/analysis.py`
  自动计算一致率与 Cohen κ。

## 策略集合 F（|F| = 可用澄清方式数 = 4）

实现于 `internal/fallback/fallback.go`：

| 策略 | 澄清方式 | 适用类型 | 恢复机制 |
|---|---|---|---|
| S1 | 结构化选项反问（类目 chips） | T1 | 点选/追问补齐领域实词 → 实词版查询 |
| S2 | 开放式追问（示例 + 热门问题 + 转人工） | T4/低置信 | 用户补充业务对象；超纲走人工 |
| S3 | 上下文确认反问（引用历史实体） | T2 | `history_user + 当前句` 拼接重检 |
| S4 | 候选问法确认（同义词改写 + Top3 候选） | T3 | `SynonymMap` 扩展术语后召回候选 |

路由 `fallback.Route` 只使用可观测信号（泛化词表检测、指代标记、同义词命中、
BM25 顶分置信门 2.0），不读取类型标签；实跑混淆矩阵见
`artifacts/tables/router_confusion.csv`。

## 评测产物

- `artifacts/eval/per_query.jsonl`：逐条问句的原始/恢复双臂指标、Top5、路由、卡片、随机逐问均值。
- `artifacts/eval/metrics.json`：组级汇总、2000 次随机零假设样本、置换 p、路由混淆。
- `artifacts/eval/headline_t1_zenmeban.json` / `headline_c0_reset.json`：头条问句逐词项 df/idf 与打分贡献。
- `artifacts/tables/`：表 A-D、空召回全量明细 `empty_cases.csv`、逐问指标、标注一致性。
- `artifacts/figures/`：图 1 随机等价秩检验、图 2 空召回率对比、图 3 头条噪声排序、
  图 4 占比偏差、图 5 澄清漏斗。
