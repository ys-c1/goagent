# freshlab 自动结果表（由 `go run ./cmd/freshlab` 写出）

- 生成参数：主种子 20261203；复制窗口 R=128；κ=0.0001/s；ε=1.00%；λ=5/s；窗口 1800000ms
- 反解区间：T_min=1.60s（成本 1.60s / 延迟 1.44s） ≤ TTL ≤ T_max=100.50s（ε 决定）；工程推荐带 10–90s

## 表1 四组有效期（四个库存工具）pooled 128 窗口

| 组 | 工具 | TTL(s) | 决策数 | 过期错误数 | 错误率 | 对ε=1%偏差(pp) | 相对偏差 | 超区间? | 上游调用 | 命中率 | 成本(元,pooled) | 平均延迟(ms) | P95(canon,ms) | 最大年龄(s) |
|---|---|---:|---:|---:|---:|---:|---:|:---:|---:|---:|---:|---:|---:|---:|
| G1 | `inventory.realtime_stock` | 10 | 1153548 | **387** | 0.034% | -0.966 | -96.6% | 否 | 22647 | 98.04% | 45.2940 | 4.82 | 3 | 10 |
| G2 | `inventory.stock_query` | 60 | 1153548 | **3378** | 0.293% | -0.707 | -70.7% | 否 | 3840 | 99.67% | 3.8400 | 2.35 | 3 | 60 |
| G3 | `inventory.warehouse_snapshot` | 300 | 1153548 | **13859** | 1.201% | +0.201 | +20.1% | **是/超期** | 768 | 99.93% | 0.6144 | 2.14 | 3 | 300 |
| G4 | `inventory.stock_snapshot` | 600 | 1153548 | **30368** | 2.633% | +1.633 | +163.3% | **是/超期** | 384 | 99.97% | 0.3840 | 2.06 | 3 | 600 |

## 表2 两个极端基线（同一配对流量）

| 基线 | 策略 | 决策数 | 过期错误数 | 错误率 | 对ε偏差(pp) | 上游调用 | 成本(元,pooled) | 平均延迟(ms) | P99(canon,ms) | 最大年龄(s) |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| BASE-LEGACY | `legacy_none_marker` | 1153548 | **72726** | 6.305% | +5.305 | 128 | 0.1280 | 2.02 | 3 | 1800.0 |
| BASE-ALWAYS | `always_refresh` | 1153548 | **13** | 0.001% | -0.999 | 1153548 | 1153.5480 | 171.96 | 367 | 0.0 |

## 表3 事故脚本对照（t=600s 十分钟锚点）

| 策略 | 订单 | t(s) | 缓存行为 | 带时间戳 | 快照年龄(s) | 快照库存 | 真实库存 | 结局 |
|---|---|---:|---|:---:|---:|---:|---:|---|
| legacy_none_marker | ORD-000 | 0 | legacy_prime | false | 0 | 12 | 12 | success |
| legacy_none_marker | ORD-A-599s | 599 | legacy_reuse | false | 599 | 12 | 0 | stale_error |
| legacy_none_marker | ORD-B-600s | 600 | legacy_reuse | false | 600 | 12 | 0 | stale_error |
| ttl_G1_10s | ORD-000 | 0 | refresh | true | 0 | 12 | 12 | success |
| ttl_G1_10s | ORD-A-599s | 599 | refresh | true | 0 | 0 | 0 | correct_reject |
| ttl_G1_10s | ORD-B-600s | 600 | hit | true | 1 | 0 | 0 | correct_reject |
| ttl_G2_60s | ORD-000 | 0 | refresh | true | 0 | 12 | 12 | success |
| ttl_G2_60s | ORD-A-599s | 599 | refresh | true | 0 | 0 | 0 | correct_reject |
| ttl_G2_60s | ORD-B-600s | 600 | hit | true | 1 | 0 | 0 | correct_reject |
| ttl_G3_300s | ORD-000 | 0 | refresh | true | 0 | 12 | 12 | success |
| ttl_G3_300s | ORD-A-599s | 599 | refresh | true | 0 | 0 | 0 | correct_reject |
| ttl_G3_300s | ORD-B-600s | 600 | hit | true | 1 | 0 | 0 | correct_reject |
| ttl_G4_600s | ORD-000 | 0 | refresh | true | 0 | 12 | 12 | success |
| ttl_G4_600s | ORD-A-599s | 599 | hit | true | 599 | 12 | 0 | stale_error |
| ttl_G4_600s | ORD-B-600s | 600 | refresh | true | 0 | 0 | 0 | correct_reject |
| always_refresh | ORD-000 | 0 | always_refresh | true | 0 | 12 | 12 | success |
| always_refresh | ORD-A-599s | 599 | always_refresh | true | 0 | 0 | 0 | correct_reject |
| always_refresh | ORD-B-600s | 600 | always_refresh | true | 0 | 0 | 0 | correct_reject |

## 表4 ε 敏感性（右端 T_max）

| 业务容忍 ε | T_max(s) | 四组判定 |
|---:|---:|---|
| 0.50% | 50.1 | 1 组在界内 / 3 组超期 |
| 1.00% | 100.5 | 2 组在界内 / 2 组超期 |
| 2.00% | 202.0 | 2 组在界内 / 2 组超期 |

## 表5 调用日志审计

| 日志组 | 记录行数 | 全量重算 | 年龄不一致 | TTL违例 | 版本不一致 | 结局不一致 | 结论 |
|---|---:|:---:|---:|---:|---:|---:|:---:|
| G1 | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |
| G2 | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |
| G3 | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |
| G4 | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |
| BASE-LEGACY | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |
| BASE-ALWAYS | 9043 | 9043 | 0 | 0 | 0 | 0 | ✅ 通过 |

> 逐行日志见 `call_log_*.csv`；独立重算抽查见 `scripts/audit_call_logs.py` 与 `log_audit_sample.csv`。
