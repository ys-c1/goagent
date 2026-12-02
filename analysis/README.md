# analysis/ —— 疑问词主导排序与停用词规则化分析

本目录是任务「`这个功能怎么用啊` 检索抓住『怎么』召回一堆操作手册」的完整证据与复现工程。
主报告：[`REPORT.md`](REPORT.md)（结论、证据、规则集合、四组比对与占比偏差）；
全量词表与规则：[`WORDLIST.md`](WORDLIST.md) / [`data/stopwords200.txt`](data/stopwords200.txt)（200 词）。

## 目录

- `data/corpus.json` —— 24 篇中文操作手册评测语料（生产切分器切成 63 块）
- `data/queries.json` —— 6 示例问句 E1–E6、四组×10 评测问句 G1–G4、4 误伤探针 P1–P4、24 占比梯度变体 X/L
- `data/annotations.json` —— 50 条问句的人工文档级金标与标注依据
- `data/content_lexicon.txt` —— 词级裁剪用领域内容词典（保护实词，模拟分词器）
- `data/stopwords200.txt` / `stopwords_rules.json` —— 由 `internal/stopword` 导出的 200 词表与 8 条规则
- `lab/main.go` —— Go 实验台，**评分全部调用生产代码** `internal/retrieve`（Terms/BM25/Score）
- `stats.py` —— 相关性、四组误召比对、占比偏差、误伤统计；生成 `results/tables.md` 与 `results/figures/*.svg`
- `results/` —— `runs.json`（逐条结果）、`exp1.json`（梯度实验）、`e1_dive.json`（E1 归因/消融）、`stats.json`、`tables.md`、`figures/`

## 复现（仓库根目录执行）

```bash
make test                                                      # Go 测试（含 200 词/8 规则强校验）
go run ./analysis/lab -data=analysis/data -out=analysis/results # 跑实验并导出词表产物
python3 -I analysis/stats.py                                   # 统计 + 表格 + 图
```

## 配置口径

| 配置 | 含义 |
|---|---|
| M0-raw | 原始问句直接过生产分词+BM25（现状系统等价） |
| M1-legacy-seg | 旧虚词表 C8（54 词，R8）词级删除后重切分 |
| M2-rules-seg | 200 词八类规则表词级删除后重切分（主推） |
| M1/M2-termfilter | 不对字符串裁剪，只过滤 `retrieve.Terms` 词项（最小侵入对照） |

评测 K=10（深度分析）与 K=3（产品默认口径）同时统计；误召 = TopK 中 DocID 不在人工金标内的块。
