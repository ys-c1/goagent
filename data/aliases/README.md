# 别名词典（按语种分表）

本目录是实体归一化的唯一词典来源，**中英文别名分表存放、分开查询**：

- [`zh.json`](zh.json) —— 中文分表：只放中文写法（含中英混写，如 `幂等 Key`，
  因为它在中文语料中以中文实体的写法出现，语种判定为 `zh`）。
- [`en.json`](en.json) —— 英文分表：只放英文写法（如 `Idempotency-Key`、`Webhook`）。

## 条目结构

每条目：

```json
{ "id": "ent.idempotency-key", "canonical": "幂等键", "aliases": ["幂等 Key"] }
```

- `id` 是**跨语种共享的规范实体标识**。中文表与英文表用同一个 `id` 汇合
  （例如 `ent.idempotency-key` 同时出现在两张表），而不是把中英文写法塞进
  一张映射表互查。
- `canonical` 是该语种下的规范写法；`aliases` 是该语种下实测出现过的其他写法。
- 英文表中部分实体只有规范名、没有别名（如 `Idempotency-Key`）：这一行仍
  不可少——它让英文写法在**英文分表内**就能解析到共享 `id`，否则该英文节点
  无法与中文实体汇合。

## 最小条目集

当前词典是针对 `data/kb/graph_links.json`（50 条抽取链接）与
`data/kb/entities.json` 金标簇推导的**最小投影**：

- 9 个在图谱中被拆成多种写法的可证明实体；
- 每个实体涉及的每个语种恰有 1 行 → 中文 9 行 + 英文 9 行 = 18 个分表条目；
- 共 13 条显式别名；词典中的每个写法都在链接语料中实际出现，没有投机条目；
- 金标簇中的每个写法都被对应分表行覆盖（核对由
  `internal/aliasaudit` 的 `MinimalReport.OK` 与
  `TestMinimalDictionaryIsExactlyTheProjection` 强制）。

## 查找方向

解析器 `internal/alias` 对每个带语种的查询执行：

1. **正查**：别名归一键 → 词条（`Via=forward`）；
2. **反查兜底**：正查未命中时，用规范名反查索引定位词条（`Via=reverse`），
   保证规范写法本身也归到同一实体；
3. 仍未命中：以归一化字面量作为节点 ID 入图（新写法不丢弃、不静默合并），
   并在报告中计入 `unknown`。

检索侧用同一词典做双向扩展：先 spotting + 解析，再沿
“规范实体 → 该语种全部写法”反查补词；跨语种扩展只通过共享 `id` 显式取
另一张分表，不产生混表查询。

重新核对：`make alias-check`（报告写到 `artifacts/alias_report.md`）。
