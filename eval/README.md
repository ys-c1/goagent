# eval — 评测集治理与划分键泄漏审计

本包是评测工单三条硬要求的可执行参考实现，也是 `cmd/evalaudit` 的库：

1. **评测集按用户切分**：入口闸门 `ValidateUserSplitKey` 要求划分键与 `user_id`
   在用户维度上一一对应（`K ↔ U`）；`GroupedSplit` 按键值整组切分，
   `AssertNoUserOverlap` 在切分后做零跨侧兜底断言。
2. **参考答案先封存**：`SealDataset` 对每条参考答案的规范化 JSON 算 SHA-256，
   再生成清单哈希；评测前必须 `VerifyManifest` 通过。来源白名单只有
   `human_sealed` / `human_reviewed`，`model_generated` 在封存入口直接拒收
   （`ValidateProvenance`）。
3. **指标按场景分桶**：`aggregateByScenario` 先在六个场景桶内算
   全对率 / 槽位召回 / Token-F1，再做场景等权宏平均（`macro`）。

## 运行示例审计（2000 条样本 / 200 个用户）

```sh
make eval
# 或
go run ./cmd/evalaudit --out artifacts/eval
```

产物：

| 文件 | 内容 |
|---|---|
| `artifacts/eval/dataset.jsonl` | 确定性示例集（含 `sample_id/session_id/conversation_id/user_id/account_id` 全部候选键、场景、封存参考答案与槽位） |
| `artifacts/eval/gold_manifest.json` | 参考答案封存清单（逐条 SHA-256 + 清单哈希） |
| `artifacts/eval/results.json` | 闸门报告、键集合反解、四键切分统计、分桶指标、复核面板、超 10% 发现 |
| `artifacts/eval/manual_review_panel.json` | 240 条分层人工复核面板记录（40/场景） |
| `artifacts/eval/split_key_table.md` | 自动生成的对照 Markdown 表 |

测试：`go test ./eval/`（闸门、防篡改、切分不变量、四键结论结构与确定性）。
个案追踪：`EVAL_SPOT=1 go test -run TestSpotDump -v ./eval/`。

## 四组划分键

| 键 | 粒度 | 键值数（示例集） | 入口判定 |
|---|---|---:|---|
| `sample_id` | 样本（行级随机） | 2000 | 拦截：2000 键值对 200 用户 |
| `session_id` | 会话 | 600（每用户 3 会话） | 拦截：每用户多键值 |
| `conversation_id` | 对话/线程 | 400（每用户 2 对话） | 拦截：每用户多键值 |
| `user_id` | 用户 | 200 | **放行**：与用户 1:1 |
| `account_id` | 账户（示例中与用户 1:1） | 200 | **放行**：等价用户维度键 |

`scenario` 是指标分桶轴，不是用户切分键；`tenant_id/org_id` 类更粗的键
回答的是组织级泛化轴，不满足本入口的用户维度唯一策略。

## 审计沙盘的泄漏通道

示例应答器 `Answerer` 复用 `internal/retrieve` 的 BM25 + CJK 二元组分词：

- 全局索引：六个场景的公共知识页（所有切分协议下不变，只含全局事实）；
- 用户记忆索引：**仅由本次切分训练侧样本的问答构成**，按 `user_id` 隔离。

因此划分键越细，评测侧用户越可能在训练侧存在同用户兄弟样本，用户私有槽位
（订单号、地区、套餐、扣费日、设备、等级、工单号）越容易被 BM25 召回并填充。
这是对“同一用户两条样本分到两边 → 指标虚高”的受控复现；应答器是确定性
替身，用于隔离划分键效应，不代表 goagent 真实模型答案质量。

## 接入真实评测集

把真实数据装载成 `[]eval.Sample`（字段见 `types.go`），然后：

```go
cfg := eval.DefaultConfig() // 规模参数按真实集调整
samples := loadYourDataset()          // 必须带 user_id 与人工参考答案
manifest, err := eval.SealDataset(samples, seed, time.Now()) // 先封存
if err != nil { /* 含模型生成参考答案时这里会失败 */ }
if err := eval.VerifyManifest(samples, manifest); err != nil { /* 拦截 */ }
report, err := eval.AuditSealed(samples, manifest, cfg, time.Now())
```

生产流水线只允许 `ProductionKey = "user_id"`（或与之一一对应的稳定账户假名）；
四键对照可作为周期性“划分键敏感性审计”以 `RunAudit` 同款方式跑在真实数据上，
`FindingsOver10` 即需要在报告中显式列出的虚高键。
