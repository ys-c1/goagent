# goagent

RAG 知识增强骨架：切分、召回、重排、提示词预算、流式解析、工具编排。

- `api/` 对外入口，`Options` 是参数声明处；`api/security.go` 暴露身份/策略/安全注册表别名
- `internal/chunk/` 窗口切分（句末回退）与 token 粗估
- `internal/retrieve/` 倒排 + BM25-lite + 融合重排
- `internal/prompt/` 槽位替换与预算裁剪
- `internal/stream/` SSE 增量解析、结构化输出抽取
- `internal/tools/` 工具注册与多步编排（含人工确认）；`secure.go` 是携带调用者身份的安全注册表
- `internal/authz/` 安全内核：`Principal` 身份传播、按角色下发的 RBAC 策略、字段级白名单投影、决策审计
- `internal/orders/` 多租户订单域（合成数据）与两套工具：`LegacyAllTools`（不裁剪旧版）/ `SecureAllTools`（服务端裁剪版）
- `internal/eval/` 100 用例红队语料（19 个越权攻击）+ 两版对照判定与耗时统计
- `config/tools.json` 必须限权的工具清单与定级；`config/rbac.json` 按角色下发的工具授权与字段白名单
- `cmd/goagent/` 命令行演示；`cmd/secbench/` 权限裁剪对照基准，产出 `artifacts/security-*`

```
make test          # vet + 全量单测（含 19%→0% 不变量与角色字段差异）
make secbench      # 两版对照，重新生成 artifacts/security-report.md 等
make bench         # Legacy vs Secure 全语料/投影 benchmark
go run ./cmd/goagent demo
```

## 多租户工具权限：问题与修法

**事故模型**：只读查询工具（订单/客户/退款/审计）的旧签名是 `Fn(arg string)`，
调用链上没有调用者身份；权限只校验“是否登录”。模型被提示词诱导或参数伪造
（`tenant_id`、单号枚举）后，工具直接返回全租户、全列数据，模型把别家订单念给用户。

**对照基线（`make secbench` 实测，100 个脚本化调用 = 81 合规 + 19 越权攻击）**：

| 指标 | 不裁剪版 | 裁剪版 |
|---|---:|---:|
| 越权调用占比 | **19.0%（19/100，一成九）** | **0.0%** |
| 跨租户泄漏记录 | 117 行 | 0 |
| 越权字段单元格（不该看的列） | 1822 | 0 |
| 攻击用例被阻断 | — | 19/19（12 次硬拒绝 + 7 次服务端按租户收敛为空/本租户） |
| 单调用均值 / P95 耗时 | ~57µs / ~164µs | ~46µs / ~151µs（投影后 JSON 更小，均值反而下降约 20%） |

数字随机器负载略有波动，以 `artifacts/security-report.md` 与 `security-metrics.json`
当次运行为准；`internal/eval` 的测试把 19%→0% 钉成回归不变量。

### 必须限权的工具集合（6 个）

`order.get`、`order.list`、`order.search`、`customer.get`、`refund.list`、`audit.list`
——全部触达租户私有数据，必须同时满足：携带身份、租户隔离、字段裁剪。
`kb.search`（公共文档）、`time.now`、`calc` 不触达租户数据，不纳入限权集合。
定级与理由见 `config/tools.json`。

### 防护链路（可证明）

1. **身份强制携带**：认证入口把 `authz.Principal{UserID,TenantID,Role}` 写入
   `context`；`tools.SecureRegistry.Call` 对缺失身份返回 `ErrNoPrincipal`；
   数据层 `orders.Store` 的每个读方法显式接收 `Principal` 并校验，
   不携带身份在类型/运行时都拿不到数据。模型参数里的 `tenant_id`/`role`/`fields`
   不能作为身份来源。
2. **服务端租户裁剪**：查询硬编码 `tenant_id == Principal.TenantID` 谓词；
   `tenant_id` 参数不进入查询结构，夹带时只写审计。跨租户单号返回 `ErrForbidden` 并留痕。
3. **字段级裁剪**：结果在服务端按 `config/rbac.json` 的角色字段白名单投影后才序列化，
   模型请求的 `fields` 与白名单取交集，越权列不出现在响应中（信封 `dropped_fields` 可查）。
4. **按角色下发**：策略是 JSON 数据文件，改角色/字段只需改 `config/rbac.json`
   （`authz.LoadPolicyFile`）；`authz.BuiltinPolicy` 是同矩阵代码默认，
   `policy_test.go` 校验两者不漂移。
5. **审计**：边界 allow/deny 与数据层 project/block 全部进 `authz.AuditLog`
   （user/tenant/role/tool/reason/rows/fields），`secbench` 另落
   `artifacts/security-audit.jsonl`。

### 运营 vs 客服字段差异（摘要）

- **运营 `ops`**：可见 `cost/profit/payment_account/channel/warehouse/category`
  等经营结算字段；不可见 `customer_phone/email/shipping_address/id_card`。
- **客服 `support`**：可见订单状态/金额与客户 `phone/email/address` 等履约联系字段；
  不可见成本、毛利、结算账户、渠道、仓库、身份证，且**无权调用 `audit.list`**（边界拒绝）。
- **管理员 `admin`**：本租户全列 + 审计；租户边界仍强制。

### 两版对照如何复现

```bash
make test       # 回归：TestCorpusBaseline19Percent 等
make secbench   # 重新生成 artifacts/security-{report.md,metrics.json,cases.csv,audit.jsonl}
make bench      # BenchmarkLegacyCorpusRound / BenchmarkSecureCorpusRound / BenchmarkProjectionOrderList
```

`artifacts/security-cases.csv` 是 100 个用例逐例的两版判定（越权标志、泄漏行/单元格、
耗时），可直接用于核对越权条数与响应耗时变化。
