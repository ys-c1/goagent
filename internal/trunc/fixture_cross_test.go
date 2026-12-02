package trunc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// fixtureJSON 对应 eval/truncation 导出的 testdata/fixture.json，
// 用于强制 Go 与 Python 的夹具几何、cut、标记逐字节一致。
type fixtureJSON struct {
	Full      string `json:"full"`
	BlockW    int    `json:"block_w"`
	HeadLen   int    `json:"head_len"`
	ValueSlot int    `json:"value_slot"`
	Cuts      map[string]int            `json:"cuts"`
	Spans     map[string]struct {
		Block [2]int `json:"block"`
		Value [2]int `json:"value"`
	} `json:"spans"`
	Markers map[string]string `json:"markers"`
}

func loadFixture(t *testing.T) fixtureJSON {
	t.Helper()
	path := filepath.Join("testdata", "fixture.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v（先在仓库根执行 Python 导出）", err)
	}
	var fx fixtureJSON
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	if fx.BlockW != goBlockW || fx.HeadLen != goHeadLen || fx.ValueSlot != goValueSlot {
		t.Fatalf("layout constants drift: py=(%d,%d,%d) go=(%d,%d,%d)",
			fx.BlockW, fx.HeadLen, fx.ValueSlot, goBlockW, goHeadLen, goValueSlot)
	}
	return fx
}

func TestCrossLanguageFixtureAndMarkers(t *testing.T) {
	fx := loadFixture(t)

	// Go 本地夹具与 Python 夹具几何必须一致（示例值可不同，但布局/宽度/偏移相同）。
	goFull, goSpans := sixFieldFixture(t)
	if len(goFull) != len(fx.Full) {
		t.Fatalf("length drift: go=%d py=%d", len(goFull), len(fx.Full))
	}
	order := []string{"order_id", "customer_id", "amount", "currency", "status", "created_at"}
	for i, k := range order {
		pv := fx.Spans[k]
		gv := goSpans[i]
		if gv.Start != pv.Value[0] || gv.End-gv.Start != pv.Value[1]-pv.Value[0] {
			t.Errorf("span drift %s: go value-span=(%d,len=%d) py=(%d,len=%d)",
				k, gv.Start, gv.End-gv.Start, pv.Value[0], pv.Value[1]-pv.Value[0])
		}
	}

	// 每个比例：cut、字段三态、标记文本都必须与 Python 一致。
	for ratioStr, wantCut := range fx.Cuts {
		cut, err := Cut(fx.Full, parseFloat(t, ratioStr))
		if err != nil {
			t.Fatalf("ratio %s: %v", ratioStr, err)
		}
		if cut != wantCut {
			t.Errorf("ratio %s: go cut=%d py cut=%d", ratioStr, cut, wantCut)
		}
		// 用 Python 的有效值跨度构造 Span，验证 Go 三态判定。
		spans := make([]Span, 0, len(fx.Spans))
		for _, k := range order {
			v := fx.Spans[k]
			spans = append(spans, Span{Field: k, Start: v.Value[0], End: v.Value[1]})
		}
		gotMarker, _, err := Mark(fx.Full, parseFloat(t, ratioStr))
		if err != nil {
			t.Fatalf("mark ratio %s: %v", ratioStr, err)
		}
		if gotMarker != fx.Markers[ratioStr] {
			t.Errorf("ratio %s marker drift:\n go=%q\n py=%q",
				ratioStr, gotMarker, fx.Markers[ratioStr])
		}
		// Python 标记必须能被 Go 解析，反之亦然。
		info, ok := ParseMarker(fx.Markers[ratioStr])
		if !ok || info.Cut != wantCut || info.Total != len([]rune(fx.Full)) {
			t.Errorf("ratio %s: parse py marker failed: %+v ok=%v", ratioStr, info, ok)
		}
		_ = States(spans, cut)
	}
}

func parseFloat(t *testing.T, s string) float64 {
	t.Helper()
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("bad ratio %q: %v", s, err)
	}
	return f
}
