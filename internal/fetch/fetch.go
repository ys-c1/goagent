// Package fetch 是抓取类工具的公共部分：把整页 HTML 抽成可归档的正文，
// 并给出与摘要层配套的预算策略。
//
// 分段编号以"抽取后的正文"为准：HTML 标签、脚本、样式不计入段号。
// 因此 [doc@第N段] 能直接定位到正文的第 N 段（每段固定 rune 宽度），
// 回查时以同一份正文为源文逐字比对。
package fetch

import (
	"regexp"
	"strings"

	"goagent/internal/excerpt"
	"goagent/internal/model"
)

var (
	stripScript  = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	stripStyle   = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	stripComment = regexp.MustCompile(`(?is)<!--.*?-->`)
	blockTag     = regexp.MustCompile(`(?is)<(p|div|br|li|h[1-6]|tr|td|section|article)[^>]*>`)
	anyTag       = regexp.MustCompile(`(?is)<[^>]+>`)
	blank        = regexp.MustCompile(`\s{2,}`)
)

// Clean 去掉脚本、样式、注释与全部标签，把块级元素换成换行，压缩空白。
// 输出是幂等的：Clean(Clean(x)) == Clean(x)。
func Clean(html string) string {
	s := stripComment.ReplaceAllString(html, "")
	s = stripScript.ReplaceAllString(s, "")
	s = stripStyle.ReplaceAllString(s, "")
	s = blockTag.ReplaceAllString(s, "\n")
	s = anyTag.ReplaceAllString(s, " ")
	s = strings.NewReplacer(
		"&nbsp;", " ", "&lt;", "<", "&gt;", ">", "&amp;", "&", "&quot;", `"`, "&#39;", "'",
	).Replace(s)
	// 逐行规整：压空白、去行首行尾空格、合并空行，保证分段边界可复算。
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, ln := range lines {
		ln = strings.TrimSpace(blank.ReplaceAllString(ln, " "))
		if ln == "" {
			continue
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// Doc 是抓取并清洗后的一页正文。
type Doc struct {
	URL   string
	Title string
	Text  string // Clean 之后的正文，分段与回查都以它为准
}

// Summarizer 返回一个把抓取结果装箱的摘要器。
// 预算、分段宽度、长短文阈值与各自保留段数全部由 p 决定；
// 长文与短文使用不同段数，避免短文被过度摘要、长文被整页塞满。
func Summarizer(p excerpt.Policy) func(tool, arg, raw string) (model.Exsource, error) {
	return func(tool, arg, raw string) (model.Exsource, error) {
		text := Clean(raw)
		id := arg
		if id == "" {
			id = tool
		}
		return excerpt.Build(id, text, p)
	}
}

// Page 生成一页用于演示/测试的 HTML：title 固定，正文为 n 段（每段一句）。
// 句长固定，便于断言段号与回查位置。
func Page(title string, n int) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><title>")
	b.WriteString(title)
	b.WriteString("</title><script>tracking()</script><style>.x{}</style></head><body>")
	b.WriteString("<h1>")
	b.WriteString(title)
	b.WriteString("</h1>")
	for i := 1; i <= n; i++ {
		b.WriteString("<p>第")
		b.WriteString(itoa(i))
		b.WriteString("段：本节正文用于演示整页抓取后的摘要与回查定位。</p>")
	}
	b.WriteString("<footer>版权页脚</footer></body></html>")
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
