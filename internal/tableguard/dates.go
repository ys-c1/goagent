package tableguard

import "time"

// dateBase 是实验表统一的日期起点（确定性）。
func dateBase() time.Time { return time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC) }
