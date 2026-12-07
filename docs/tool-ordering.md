# 工具编排的读写排序：问题、证明与核对

## 1. 问题

工具清单只声明了 `Name/Confirm/Fn`，没有读写属性。编排器拿不到语义，只能按工具名
字典序决定执行顺序。当同一实体的写工具名字典序小于读工具时，写先执行、读后执行，
读到的是编排开始时的快照旧值，模型据此产生错误答案。

本仓库用固定数据集（`internal/orchsim`，10 次编排、5 个实体、25 次读）复现并核对。

## 2. 两种调度的实测对比

`go run ./cmd/orchaudit orchaudit`：

| 调度 | 读总数 | 读到旧值条数 | 旧值占比 |
|---|---|---|---|
| 字典序（缺陷行为，`ScheduleLexicographic`） | 25 | 7 | **28.0%** |
| 按读写属性（`ScheduleByMode`，读在前写在后） | 25 | **0** | 0.0% |

字典序下 7 条旧值的归属（逐批，见 `TestPerBatchStale`）：

| 批次 | 写实体 | 该实体读旧值条数 |
|---|---|---|
| B1 | billing（`set_billing` < `view_billing`） | 2 |
| B2 | order（`create_order` < `get_order`） | 2 |
| B3 | quota（`put_quota` < `query_quota`） | 3 |
| B4 | account（`get_account` < `update_account`，读本就在前） | 0 |
| B5 | profile（`load_profile` < `save_profile`，读本就在前） | 0 |
| B6–B10 | 纯读批次，无写 | 0 |

注意 B4/B5：字典序是否出错完全取决于工具怎么命名——这正是不能依赖名字排序的原因。

## 3. 必须前置的读工具集合

判定准则：**凡与写工具在同一次编排内成对出现的读工具，都必须排在该写之前。**
数据集中 5 个实体都各自有一个“读后写”专属批次，因此必须前置的读工具集合为：

| 读工具（必须前置） | 实体 | 配对写工具 |
|---|---|---|
| `get_account` | account | `update_account` |
| `view_billing` | billing | `set_billing` |
| `get_order` | order | `create_order` |
| `load_profile` | profile | `save_profile` |
| `query_quota` | quota | `put_quota` |

重排后核对：25 次读中读到旧值 **0 条**（`TestStaleCounts` 锁定）。

## 4. 为什么必须按读写属性排序（形式化论证）

**模型与记号。** 一次编排是一个调用序列，作用于若干实体。设编排开始时对存储拍快照，
读工具返回快照值，除非同一次编排内该实体的写工具已经执行（写即时生效）。

- `W_e`：实体 `e` 的写步骤；`R_e`：实体 `e` 的读步骤。
- 一次读 `R_e` 为**旧值（stale）** 当且仅当存在同实体写 `W_e` 在它之前执行。

**引理（旧值的充要条件）：** `R_e` stale ⇔ 执行序中存在 `W_e` 排在 `R_e` 前。
由快照语义直接成立：写之前的读看到快照（新），写之后的读看到已改值（相对快照为旧）。

**字典序不安全。** 字典序只比较工具名，与 `Mode` 无关。工具命名是任意的，总能构造
`name(W_e) < name(R_e)`，使 `W_e` 排前、`R_e` 排后，由引理该读必 stale。
数据集实测 7/25 即反例；B4/B5 又显示换一组名字就不复现——说明字典序对错误没有免疫力。

**命题（按属性排序是必要且充分的）。**

- *必要性：* 要对**任意**命名、**任意**调用集合都保证零旧值，排序依据不能是名字
  （名字可任意反转），只能是工具的读写属性。任何不基于属性的全序都能被一组名字攻破，
  回到字典序的反例。
- *充分性：* 规定 `ModeRead < ModeWrite`，做稳定分区（所有读在前、所有写在后，
  同属性内保持调用方原相对顺序）。任一读 `R_e` 执行时，写集合为空（写都在其后），
  故不存在排在它前面的 `W_e`，由引理 `R_e` 不 stale。对每个读都成立 ⇒ 整批 stale = 0。

“所有读在所有写前”比“仅同实体读在同实体写前”更强，但它不依赖名字、实现简单、
可证明安全；同属性内稳定排序保留了无依赖调用之间的原始意图。

## 5. 同实体读写必须同批成对（一致性）

`Registry.ValidatePairs` 强制：

1. **写必有配对读：** 一个实体在某次编排里被写，该次编排必须同时含它的读工具，
   否则写入没有可核对的读取基线，直接拒绝。纯读实体（只读取不写）允许单读。
2. **写不跨批：** 同一实体的写只允许落在一次编排里。若拆到跨轮次，两次编排各自拍
   快照，读到的值与写入不再处于同一一致性单元，直接拒绝。跨批只读不违反一致性，允许。

## 6. 读失败必须中断并拦下队列里的写（fail-closed）

`Registry.Orchestrate` 任一步返回错误即置 `aborted`：后续步骤不再执行，统一标记
`Result.Blocked`（带 `model.ErrBlocked`），读失败返回的错误包裹 `model.ErrReadFailed`。

这样读工具失败时，排在它后面的写步骤（含其它实体的写）全部被拦下，不会基于失败/
缺失的读取产生脏写。`TestOrchestrateReadFailureBlocksQueuedWrites` 与
`RunWithReadFailure` 验证：注入 `view_billing` 失败后，`set_billing` 进入 blocked、
失败前已执行写为空。

## 7. 代码索引

- `internal/tools/tools.go`：`Mode`/`Tool.Mode`/`Tool.Entity`、`Order`（两版调度）、
  `ValidatePairs`（配对与跨轮次）、`Orchestrate`（中断拦截）。
- `internal/model/model.go`：`Result.Blocked`、`ErrReadFailed`、`ErrBlocked`。
- `internal/orchsim/`：固定数据集、旧值模拟器、失败注入与全部核对测试。
- `cmd/orchaudit/main.go`：可运行的核对入口。
