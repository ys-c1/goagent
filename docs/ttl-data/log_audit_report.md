# 调用日志独立抽查报告（scripts/audit_call_logs.py）

数据目录：`artifacts/ttl-data`；抽查方式：全量不变量重算 + 每组 12 条等距样本 + 全部 stale 行。

**总体结论：全部校验通过**


### G1 `call_log_G1.csv`（9043 行）
年龄重算不一致 0；TTL 不变量违例 0；版本不一致 0；结局不一致 0；其中 stale_error 行 0
- [PASS] G1 全部行 served_age = t - fetched_at 重算一致
- [PASS] G1 TTL/年龄不变量全部成立（hit age<TTL，refresh age=0）
- [PASS] G1 stale/version/outcome 逐行一致
- [PASS] G1 window_summary 中存在 rep=0 台账行
- [PASS] G1 日志行数 9043 == 台账 orders 9043
- [PASS] G1 日志 stale 行数 0 == 台账 stale_errors 0

### G2 `call_log_G2.csv`（9043 行）
年龄重算不一致 0；TTL 不变量违例 0；版本不一致 0；结局不一致 0；其中 stale_error 行 0
- [PASS] G2 全部行 served_age = t - fetched_at 重算一致
- [PASS] G2 TTL/年龄不变量全部成立（hit age<TTL，refresh age=0）
- [PASS] G2 stale/version/outcome 逐行一致
- [PASS] G2 window_summary 中存在 rep=0 台账行
- [PASS] G2 日志行数 9043 == 台账 orders 9043
- [PASS] G2 日志 stale 行数 0 == 台账 stale_errors 0

### G3 `call_log_G3.csv`（9043 行）
年龄重算不一致 0；TTL 不变量违例 0；版本不一致 0；结局不一致 0；其中 stale_error 行 0
- [PASS] G3 全部行 served_age = t - fetched_at 重算一致
- [PASS] G3 TTL/年龄不变量全部成立（hit age<TTL，refresh age=0）
- [PASS] G3 stale/version/outcome 逐行一致
- [PASS] G3 window_summary 中存在 rep=0 台账行
- [PASS] G3 日志行数 9043 == 台账 orders 9043
- [PASS] G3 日志 stale 行数 0 == 台账 stale_errors 0

### G4 `call_log_G4.csv`（9043 行）
年龄重算不一致 0；TTL 不变量违例 0；版本不一致 0；结局不一致 0；其中 stale_error 行 0
- [PASS] G4 全部行 served_age = t - fetched_at 重算一致
- [PASS] G4 TTL/年龄不变量全部成立（hit age<TTL，refresh age=0）
- [PASS] G4 stale/version/outcome 逐行一致
- [PASS] G4 window_summary 中存在 rep=0 台账行
- [PASS] G4 日志行数 9043 == 台账 orders 9043
- [PASS] G4 日志 stale 行数 0 == 台账 stale_errors 0

### BASE-LEGACY `call_log_baselines.csv` 子集（9043 行，policy=legacy_none_marker）
年龄不一致 0；不变量违例 0；版本不一致 0；结局不一致 0；stale 行 0
- [PASS] BASE-LEGACY 年龄重算一致
- [PASS] BASE-LEGACY 策略年龄不变量成立
- [PASS] BASE-LEGACY 版本/结局一致
- [PASS] BASE-LEGACY 日志行数 9043 == 台账 9043
- [PASS] BASE-LEGACY stale 行数 0 == 台账 0

### BASE-ALWAYS `call_log_baselines.csv` 子集（9043 行，policy=always_refresh）
年龄不一致 0；不变量违例 0；版本不一致 0；结局不一致 0；stale 行 0
- [PASS] BASE-ALWAYS 年龄重算一致
- [PASS] BASE-ALWAYS 策略年龄不变量成立
- [PASS] BASE-ALWAYS 版本/结局一致
- [PASS] BASE-ALWAYS 日志行数 9043 == 台账 9043
- [PASS] BASE-ALWAYS stale 行数 0 == 台账 0
- [PASS] G1 台账 128 窗口 stale 合计 387 == group_summary 387
- [PASS] G1 台账 orders 合计 1153548 == group_summary 1153548
- [PASS] G2 台账 128 窗口 stale 合计 3378 == group_summary 3378
- [PASS] G2 台账 orders 合计 1153548 == group_summary 1153548
- [PASS] G3 台账 128 窗口 stale 合计 13859 == group_summary 13859
- [PASS] G3 台账 orders 合计 1153548 == group_summary 1153548
- [PASS] G4 台账 128 窗口 stale 合计 30368 == group_summary 30368
- [PASS] G4 台账 orders 合计 1153548 == group_summary 1153548
- [PASS] BASE-LEGACY 台账 stale 合计 72726 == baseline_summary 72726
- [PASS] BASE-ALWAYS 台账 stale 合计 13 == baseline_summary 13
- [PASS] 事故锚点：legacy ORD-B-600s 年龄=600000ms、输出无时间戳、结局 stale_error
- [PASS] G4(600s) 在 t=599s 仍服务旧快照 → stale_error（说明 600s 档本身不安全）
- [PASS] G1(10s) 在 t=600s 刷新到真相 0 → correct_reject（不产生失败订单）

抽查样本明细：`log_audit_sample_py.csv`（72 行）。
