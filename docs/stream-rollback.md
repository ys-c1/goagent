# 流式中断回滚：片段边界、增长锚点与核对指标

对应实现：`internal/recover/`（边界文法 + 会话状态机 + 蒙特卡洛引擎 + 真实 SSE 探针）、
`internal/stream/scan.go`（`ParseSSELine` / `ScanSSE`）、`cmd/streamlab/`（实验台）、
`api/recover.go`（对外入口）。

最新一轮固定种子（`seed=20261208`，20000 trial + 60 次真实 httptest 探针）的
完整数字与自动生成报告见：

- `artifacts/stream-rollback-report.md`
- `artifacts/stream-rollback-metrics.json`

复现：`make lab`（或 `go run ./cmd/streamlab`），测试：`make test`。

## 1. 故障模型与两版对照

流式回答在 `[DONE]` 之前因上游断连而终止。旧链路只做 SSE 拼接，断连时
已显示的最后一个不完整片段（没有句末标点的“半句话”）留在气泡里，用户会
把它当成完整答案；失败处理既不回滚片段，重试也容易从头重说。

实验台把三种行为放在**同一组断连场景**（共享切点与重试运气，配对比较）：

| 版本 | 中断处理 | 重试游标 | 角色 |
|---|---|---|---|
| `keep-no-rollback` | 原样保留残尾 | 0（整段重开、替换） | 不回滚现状 |
| `rollback-growing-anchor` | 截断到最后完整段 B | `B`（锚点随段增长） | 本方案 |
| `rollback-fixed-first-anchor` | 截断到第一个完整段 | 首段末（固定） | 题面警告的错误锚点 |

## 2. 必须回滚的片段边界

边界文法（字节偏移，始终落在 UTF-8 rune 边界）：

- 提交边界：句末终止符 `。！？…!?` + 紧随的闭合引号/括号
  `”’"'）)】]」』》`；连续重复的 `……`/`！！` 合并为一个边界序列。
- 段落边界：连续 `\n`/`\r` 视为一次段落分隔；未以句末标点闭合的行
  （标题、列表项）其换行本身构成边界；已闭合句之后的换行只是间隔。
- 非边界：`，、；;：:` 与 ASCII `.`（避免 `1.2`、版本号被误切）。

设已接收前缀为 `p`，`B = LastBoundaryEnd(p)`：

```
必须回滚的片段 = p[B:]   // 最后一个完整段之后的全部残尾
回滚后界面     = p[:B]   // 已显示锚点，继续留在屏幕上
重试续传偏移   = B       // ResumeFrom=B，上游只生成 A[B:]
```

唯一性：对 9 篇语料枚举 2726 个 rune 切点与 7238 个字节切点，逐条验证
（`ExhaustiveProof`，测试 `TestExhaustiveProofCorpus`）：

1. `B` 是前缀最后一个边界结束偏移，回滚后文本必以边界收尾；
2. 残尾 `p[B:]` 内无任何提交边界——切点 `c>B` 保留的必是半句；
3. 切点 `c<B` 会撤销至少一个已提交完整段，重试必然重播。

因此 `B` 是唯一“不残留半句且不撤销已显示完整段”的回滚切点。

## 3. 增长锚点

`Session` 维护 `Anchor{End, UnitSeq, Para, Text}`，每次 Feed 后重算，
单调前进；`EffectiveAnchor()` 在增长策略下返回最新锚点，在 Fixed 对照
策略下固化第一个完整段。第二次重试再次断连时，锚点只前进不回退
（`TestSecondFailureAdvancesAnchor`）。

20000 trial 配对结果（详见生成报告第 1、3 节）：

- 不回滚版：97.9% 的断连 trial 留下非空残尾，残尾均长 23.9 字；
  现场人口模型（每会话断连率 29%）复现残尾会话率 **28.21%**；
  以条件残尾率反推断连率 29.64% 后标定复现 **29.10%**（题面“两成九”）。
- 增长锚点版：处理后 100% 边界收尾；平均回滚 23.9 字（恰等于残尾），
  平均过滚 0 字，首次重试重放已提交内容 **0 字**，重复重放率 **0%**；
  最终拼接与规范答案逐字节相等（`TestGrowingRetryResumeMergesExactly`）。
- 固定首段对照：平均过滚 100.0 个已显示字，67.2% 的 trial 重复重播
  已显示段落；配对样例中同一断连点（274 字处、B=224、首段末=32、
  残尾=50）下 Fixed 过滚 192 字、重放 192 字。

## 4. 首字延迟与重试成功率

- 仿真延迟模型（确定性种子）给出首次重试 TTFT 与“首个新字可见延迟”
  分布：增长锚点新字延迟 p50 ≈ 441ms，不回滚整段重开 ≈ 912ms，
  固定首段 ≈ 708ms（模型参数与口径见报告第 5 节）。
- 真实链路核对：`httptest` SSE 服务器 + 真实 `net/http` +
  `stream.ScanSSE`，hijack 强关 TCP 制造真断连；60 个 trial 全部走
  “首断→回滚→锚点续传→可能再败→成功”，重试墙钟 TTFT p50 ≈ 7.1ms
  （服务器注入 6ms 上游 TTFT，loopback 口径；仿真值含握手/prefill），
  51/60 最终逐字节合并正确，小样本经验成功率 0.85（理论 0.91）。
- 重试成功率：每槽失败概率 p、R=2 时理论 `1-p²`；40000 次/点仿真在
  p=0.10…0.50 五档上经验值与理论偏差 ≤ 0.0023；主配对实验三版最终
  成功率均为 91.1%（理论 91.0%）。回滚不改变上游可靠性，但把每次重试
  限制在未提交尾段，且锚点不因重试失败回退。

## 5. 接入方式

```go
sess := api.NewRecoverSession(api.RecoverRollback, api.RecoverLastComplete)
// SSE 循环：sess.Feed(delta.Content)
// 连接在 [DONE] 前中断：
rep := sess.Interrupt(err)        // 界面已回滚到 rep.Effective.End
off := sess.BeginRetry()          // 续传游标 = 增长锚点偏移
// 以 off 作为 ResumeFrom 重新请求；新帧继续 sess.Feed
sess.Complete()                   // 收到 [DONE]
```

上游若支持断点/KV 复用，重试 TTFT 与锚点长度无关；若只能把锚点作为
assistant 前缀重放，prefill 随锚点长度温和增长（实验另给前缀模式
p50/p95 敏感性），但仍远优于整段重开后追平断点的时间。
