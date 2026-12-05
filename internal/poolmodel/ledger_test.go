package poolmodel

import "testing"

func TestDefaultLedgerCanonicalCounts(t *testing.T) {
	rec := DefaultLedger().Reconcile()

	if rec.Total != 10 {
		t.Fatalf("最近十次故障：Total=%d， want 10", rec.Total)
	}
	wantLayers := map[Layer]int{
		LayerConnection:  5, // 连接层占一半
		LayerApplication: 3, // 应用层占三成
		LayerDependency:  2, // 依赖层占两成
	}
	for _, lc := range rec.ByLayer {
		if lc.Count != wantLayers[lc.Layer] {
			t.Errorf("%s 计数=%d， want %d", lc.Layer, lc.Count, wantLayers[lc.Layer])
		}
	}
	if rec.ConnectionShare != 0.5 || rec.ApplicationShare != 0.3 || rec.DependencyShare != 0.2 {
		t.Errorf("主线占比错误：conn=%.2f app=%.2f dep=%.2f",
			rec.ConnectionShare, rec.ApplicationShare, rec.DependencyShare)
	}

	// 连接层 5 起中八成是池子耗尽 → 4 起。
	if rec.PoolExhaustInConnection != 4 {
		t.Fatalf("连接层内池耗尽=%d， want 4（5×80%%）", rec.PoolExhaustInConnection)
	}
	if got := rec.PoolExhaustShareOfConnection; got != 0.8 {
		t.Errorf("池耗尽占连接层比例=%.2f， want 0.8", got)
	}
	// 严格全量口径：4/10 = 0.4。
	if got := rec.PoolExhaustShareOfTotal; got != 0.4 {
		t.Errorf("池耗尽占全部台账比例=%.2f， want 0.4", got)
	}
	// 四起池耗尽全部对应“事务内夹远程调用”。
	if rec.TxRemotePoolExhaust != 4 {
		t.Errorf("事务内远程调用的池耗尽事故=%d， want 4", rec.TxRemotePoolExhaust)
	}
}

func TestDefaultLedgerStructure(t *testing.T) {
	l := DefaultLedger()
	if len(l) != 10 {
		t.Fatalf("台账条数=%d want 10", len(l))
	}
	seen := map[string]bool{}
	layers := map[Layer]bool{}
	for _, in := range l {
		if in.ID == "" || seen[in.ID] {
			t.Fatalf("台账 ID 为空或重复：%+v", in)
		}
		seen[in.ID] = true
		layers[in.Layer] = true
		if in.Layer != LayerConnection && in.Layer != LayerApplication && in.Layer != LayerDependency {
			t.Fatalf("未知主线 %q（归档只允许三条主线）", in.Layer)
		}
	}
	if len(layers) != 3 {
		t.Fatalf("三条主线都应出现，实为 %v", layers)
	}
}

func TestReconcileEmptyLedger(t *testing.T) {
	rec := Ledger{}.Reconcile()
	if rec.Total != 0 || rec.ConnectionShare != 0 || rec.PoolExhaustShareOfConnection != 0 {
		t.Fatalf("空台账对账应为零值：%+v", rec)
	}
}
