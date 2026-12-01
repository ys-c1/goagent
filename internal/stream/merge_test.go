package stream

import (
	"math/rand"
	"testing"
	"unicode/utf8"
)

// 把文本按 1~4 个字符随机切成增量，间隔 20~60ms 到达。
func chunkText(rng *rand.Rand, text string) ([]string, []int64) {
	rs := []rune(text)
	var texts []string
	var ats []int64
	var t int64
	for i := 0; i < len(rs); {
		n := 1 + rng.Intn(4)
		if i+n > len(rs) {
			n = len(rs) - i
		}
		t += 20 + int64(rng.Intn(41))
		texts = append(texts, string(rs[i:i+n]))
		ats = append(ats, t)
		i += n
	}
	return texts, ats
}

func runMerger(windowMs int64, texts []string, ats []int64) []Frame {
	m := NewMerger(windowMs)
	var frames []Frame
	for i, tx := range texts {
		frames = append(frames, m.Push(tx, ats[i])...)
	}
	frames = append(frames, m.Flush(ats[len(ats)-1]+1)...)
	return frames
}

// 可见边界只保证字节完整：任意窗口下，帧拼接必须逐字节还原原流，且不撕裂字符。
func TestBoundaryByteIntegrity(t *testing.T) {
	src := "球进了，主队二比一领先。客队马上换人，加强进攻。时间不多了，悬念还在！"
	for _, w := range []int64{0, 80, 200, 500} {
		rng := rand.New(rand.NewSource(42))
		texts, ats := chunkText(rng, src)
		frames := runMerger(w, texts, ats)
		got := ""
		for _, f := range frames {
			if !utf8.ValidString(f.Text) {
				t.Fatalf("w=%d 帧含非法 UTF-8: %q", w, f.Text)
			}
			got += f.Text
		}
		if got != src {
			t.Fatalf("w=%d 拼接不还原:\n got=%q\nwant=%q", w, got, src)
		}
		bs := Boundaries(texts, ats)
		for i := 1; i < len(bs); i++ {
			if bs[i].ByteOff <= bs[i-1].ByteOff {
				t.Fatalf("w=%d 边界偏移不单调: %+v", w, bs[i])
			}
		}
		if bs[len(bs)-1].ByteOff != len(src) {
			t.Fatalf("w=%d 末边界偏移=%d 全文=%d", w, bs[len(bs)-1].ByteOff, len(src))
		}
	}
}

// 断在逗号处算断句，断在句末标点不算。
func TestCommaBoundaryIsBroken(t *testing.T) {
	if !((Frame{Text: "前半句，"}).Broken()) {
		t.Fatal("逗号结尾应判为断句")
	}
	if (Frame{Text: "完整一句。"}).Broken() {
		t.Fatal("句号结尾不应判为断句")
	}
	if (Frame{Text: "完整一句！"}).Broken() {
		t.Fatal("叹号结尾不应判为断句")
	}
}

// 标点合并把断句率压下去，同时首字延迟变长：两个指标方向相反。
func TestMergeTradesLatencyForBrokenRate(t *testing.T) {
	src := "开场节奏很快，双方都在抢攻，中场倒脚频繁。主队边路突破，传中到禁区，射门被扑出！客队不急，稳住防线，等待反击机会。半场结束前，比分还是零比零。"
	windows := []int64{0, 80, 200, 500}
	var prevBroken, prevTTFC = 1.1, int64(-1)
	for _, w := range windows {
		var broken, frames int
		var ttfc int64 = -1
		// 多次随机切分取合计，平滑偶然性
		for seed := int64(0); seed < 50; seed++ {
			rng := rand.New(rand.NewSource(seed))
			texts, ats := chunkText(rng, src)
			fs := runMerger(w, texts, ats)
			for i, f := range fs {
				if i == 0 && ttfc < 0 {
					ttfc = f.AtMs - ats[0]
				}
				if f.Broken() {
					broken++
				}
				frames++
			}
		}
		rate := float64(broken) / float64(frames)
		if rate > prevBroken+1e-9 {
			t.Fatalf("w=%d 断句率 %.3f 未随窗口下降（上一档 %.3f）", w, rate, prevBroken)
		}
		if ttfc < prevTTFC {
			t.Fatalf("w=%d 首字延迟 %dms 未随窗口上升（上一档 %dms）", w, ttfc, prevTTFC)
		}
		prevBroken, prevTTFC = rate, ttfc
	}
	if prevBroken > 0.05 {
		t.Fatalf("w=500 断句率应压到 5%% 以下，实际 %.3f", prevBroken)
	}
	if prevTTFC <= 0 {
		t.Fatalf("w=500 首字延迟应明显大于 0，实际 %dms", prevTTFC)
	}
}
