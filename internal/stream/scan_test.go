package stream

import (
	"strings"
	"testing"

	"goagent/internal/model"
)

func TestParseSSELine(t *testing.T) {
	t.Run("content", func(t *testing.T) {
		d, ok := ParseSSELine(`data: {"choices":[{"delta":{"content":"ab"}}]}`)
		if !ok || d.Text != "ab" || d.Final {
			t.Fatalf("解析失败：%+v ok=%v", d, ok)
		}
	})
	t.Run("done", func(t *testing.T) {
		d, ok := ParseSSELine("data: [DONE]")
		if !ok || !d.Final {
			t.Fatalf("DONE 帧解析失败：%+v ok=%v", d, ok)
		}
	})
	t.Run("non-data", func(t *testing.T) {
		if _, ok := ParseSSELine("event: ping"); ok {
			t.Fatal("非 data 行应返回 ok=false")
		}
		if _, ok := ParseSSELine(": heartbeat"); ok {
			t.Fatal("注释行应返回 ok=false")
		}
	})
	t.Run("bad payload", func(t *testing.T) {
		if _, ok := ParseSSELine("data: {not-json"); ok {
			t.Fatal("非法 JSON 应跳过")
		}
		if _, ok := ParseSSELine(`data: {"choices":[]}`); ok {
			t.Fatal("空 choices 应跳过")
		}
	})
}

func TestParseSSEDelegatesAndIndexes(t *testing.T) {
	lines := []string{
		`: keep-alive`,
		`data: {"choices":[{"delta":{"content":"甲"}}]}`,
		`data: broken`,
		`data: {"choices":[{"delta":{"content":"乙"}}]}`,
		`data: [DONE]`,
	}
	ds := ParseSSE(lines)
	if len(ds) != 3 { // 甲、乙、DONE；坏帧与注释不计
		t.Fatalf("应得 3 帧，实得 %d：%+v", len(ds), ds)
	}
	if ds[0].Index != 0 || ds[0].Text != "甲" {
		t.Fatalf("首帧异常：%+v", ds[0])
	}
	if ds[1].Index != 1 || ds[1].Text != "乙" {
		t.Fatalf("第二帧异常：%+v", ds[1])
	}
	if ds[2].Index != 2 || !ds[2].Final {
		t.Fatalf("终止帧异常：%+v", ds[2])
	}
	if Join(ds) != "甲乙" {
		t.Fatalf("Join 应为甲乙，实得 %q", Join(ds))
	}
}

func TestScanSSE(t *testing.T) {
	src := strings.NewReader(strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"流式"}}]}`,
		``,
		`data: {"choices":[{"delta":{"content":"回滚"}}]}`,
		`data: [DONE]`,
		``,
	}, "\n"))
	var got []model.Delta
	done := false
	if err := ScanSSE(src, func(d model.Delta) {
		if d.Final {
			done = true
			return
		}
		got = append(got, d)
	}); err != nil {
		t.Fatalf("ScanSSE 报错：%v", err)
	}
	if done != true {
		t.Fatal("应回调 [DONE]")
	}
	if len(got) != 2 || got[0].Text != "流式" || got[1].Text != "回滚" {
		t.Fatalf("增量帧错误：%+v", got)
	}
	if got[0].Index != 0 || got[1].Index != 1 {
		t.Fatalf("帧序号错误：%d %d", got[0].Index, got[1].Index)
	}
}
