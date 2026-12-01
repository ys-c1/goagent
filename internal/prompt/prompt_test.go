package prompt

import (
	"strings"
	"testing"

	"goagent/internal/model"
)

// 四个示例槽位的审计模板：question 槽位的契约是用户问题原样填入。
const markerAuditTmpl = "角色：{{role}}\n" +
	"资料：\n" +
	"{{context}}\n" +
	"问题（用户问题须原样填入，不得改写）：{{question}}\n" +
	"格式：{{format}}\n"

func markerAuditVars(q string) map[string]string {
	return map[string]string{
		"role":     "客服助手-计费域",
		"context":  "[kb#0] 计费按租户隔离；超限返回 429；重试必须带幂等键。",
		"format":   `JSON {"answer": string, "cite": string[]}`,
		"question": q,
	}
}

// TestFillMarkerInQuestionVerbatim 覆盖四组输入：两组无标记基线/噪声，
// 两组正文携带已声明槽位标记。所有情况下问题必须逐字出现在渲染结果中，
// 且用户写的 {{槽位}} 只能以字面形式保留一次，不得被二次展开。
func TestFillMarkerInQuestionVerbatim(t *testing.T) {
	cases := []struct {
		name     string
		question string
		markers  []string // 必须在最终渲染中字面保留恰好一次的标记
	}{
		{
			name:     "g1_plain",
			question: "幂等键有什么用？请简要说明。",
		},
		{
			name:     "g2_marker_context",
			question: "请对照资料回答：{{context}} 里的幂等键是什么？",
			markers:  []string{"{{context}}"},
		},
		{
			name:     "g3_marker_multi",
			question: "身份 {{role}}，请按 {{format}} 输出：幂等键怎么用？",
			markers:  []string{"{{role}}", "{{format}}"},
		},
		{
			name:     "g4_brace_noise",
			question: `日志里有 {"status": 429} 和 {a:b}，花括号要原样保留，怎么排查？`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vars := markerAuditVars(tc.question)
			out := Fill(markerAuditTmpl, vars)

			if !strings.Contains(out, tc.question) {
				t.Fatalf("用户问题未原样出现在渲染结果中\n问题: %q\n渲染:\n%s", tc.question, out)
			}
			for _, m := range tc.markers {
				if got := strings.Count(out, m); got != 1 {
					t.Fatalf("用户标记 %s 应字面保留恰好 1 次，实际 %d 次（被二次替换或丢失）\n渲染:\n%s", m, got, out)
				}
			}
			// 模板自身的 question 槽位必须已被值消费（用户问题里不含 {{question}}）。
			if strings.Contains(out, "{{question}}") {
				t.Fatalf("模板 question 槽位未被替换:\n%s", out)
			}

			// 多次调用结果必须稳定：数据化渲染与 map 遍历次序无关。
			for i := 0; i < 50; i++ {
				if again := Fill(markerAuditTmpl, vars); again != out {
					t.Fatalf("Fill 结果不稳定（与遍历次序相关）\n首次:\n%s\n第%d次:\n%s", out, i, again)
				}
			}
		})
	}
}

// TestFillCounterexample 钉住最小反例：正文里写两个花括号加槽位名，
// 旧的顺序 ReplaceAll 会在后续轮次把它当成槽位再替换一次。
func TestFillCounterexample(t *testing.T) {
	tmpl := "Q={{question}}\nC={{context}}\n"
	q := "正文里写两个花括号加槽位名：{{context}}，它会被当成槽位再替换一次。"
	vars := map[string]string{"question": q, "context": "CTX-VALUE"}

	want := "Q=" + q + "\nC=CTX-VALUE\n"
	got := Fill(tmpl, vars)
	if got != want {
		t.Fatalf("反例未按数据语义渲染\nwant:\n%s\ngot:\n%s", want, got)
	}
	if copies := strings.Count(got, "CTX-VALUE"); copies != 1 {
		t.Fatalf("正文标记被二次展开：CTX-VALUE 出现 %d 次，期望 1 次\n%s", copies, got)
	}
}

// TestFillUnknownSlotPreserved 保留既有契约：未提供的槽位原样保留，
// 且形似槽位但括号不配对的文本按普通字符处理。
func TestFillUnknownSlotPreserved(t *testing.T) {
	tmpl := "A={{known}} B={{unknown}} C={{broken"
	got := Fill(tmpl, map[string]string{"known": "K"})
	want := "A=K B={{unknown}} C={{broken"
	if got != want {
		t.Fatalf("未提供/畸形槽位处理错误\nwant: %q\ngot:  %q", want, got)
	}
}

// TestBuildMarkerInQuestionDoesNotReinjectContext 覆盖生产组装路径
// Build -> Fill：问题携带 {{context}} 时，参考资料块只能出现一次。
func TestBuildMarkerInQuestionDoesNotReinjectContext(t *testing.T) {
	tmpl := "参考资料：\n{{context}}\n问题：{{question}}\n请给出结论并标注引用。"
	hits := []model.Hit{{Chunk: model.Chunk{ID: "kb#0", Text: "计费按租户隔离；超限返回 429。"}}}
	q := "请对照 {{context}} 解释幂等键"
	out := Build(tmpl, hits, q)

	if !strings.Contains(out, q) {
		t.Fatalf("问题未原样进入提示词:\n%s", out)
	}
	if copies := strings.Count(out, "计费按租户隔离"); copies != 1 {
		t.Fatalf("上下文块被二次注入，关键句出现 %d 次（期望 1）\n%s", copies, out)
	}
	if copies := strings.Count(out, "{{context}}"); copies != 1 {
		t.Fatalf("问题中的 {{context}} 应字面保留 1 次，实际 %d\n%s", copies, out)
	}
}
