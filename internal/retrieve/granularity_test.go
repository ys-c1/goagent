package retrieve

import (
	"strings"
	"testing"
	"unicode"

	"goagent/internal/model"
)

// 本文件是切词粒度对照实验：同一份中英混写语料、同一批带人工标注的查询，
// 分别用「按词（只在空白/标点处断）」「按字」「按语言分流（terms）」三条路径
// 建索引并检索，测量空召次数与索引规模，验证粒度同时决定召回与索引规模。

// tokWord 只在空白与标点处断词：整段中文run成为一个 token。
func tokWord(s string) []string {
	s = strings.ToLower(s)
	return strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
}

// tokChar 逐字切：中文被切开，英文也被拆成字母。
func tokChar(s string) []string {
	s = strings.ToLower(s)
	var out []string
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		out = append(out, string(r))
	}
	return out
}

// 语料：24 块，每块一句中文（含一个嵌在长 run 里的关键短语）加一句英文。
// 英文部分刻意不含字母 z/q，保证「不可答英文查询」在按字路径下也无任何字母可命中。
var granCorpus = []model.Chunk{
	{ID: "c01", DocID: "kb", Text: "我们的向量数据库支持近似最近邻检索。the vector index stores embeddings for fast search"},
	{ID: "c02", DocID: "kb", Text: "所有重试请求必须携带幂等键防止重复扣款。every retry carries an idempotency key for safety"},
	{ID: "c03", DocID: "kb", Text: "网关的限流策略按租户维度独立计数。the rate limit counts each tenant separately"},
	{ID: "c04", DocID: "kb", Text: "缓存穿透发生时请求会直达数据库。a cache miss storm hits the database directly"},
	{ID: "c05", DocID: "kb", Text: "消息队列堆积时消费者会自动扩容。the message broker scales consumers when lag grows"},
	{ID: "c06", DocID: "kb", Text: "灰度发布先把流量切给百分之五的用户。a canary release shifts five percent of traffic first"},
	{ID: "c07", DocID: "kb", Text: "熔断器在连续超时后自动打开。the circuit breaker opens after consecutive timeouts"},
	{ID: "c08", DocID: "kb", Text: "分布式锁通过租约避免死锁。a distributed lock uses leases to avoid deadlock"},
	{ID: "c09", DocID: "kb", Text: "数据倾斜让少数节点承担大部分计算。data skew overloads a few worker nodes"},
	{ID: "c10", DocID: "kb", Text: "日志采样在高峰期降低存储成本。log sampling cuts storage cost during peak hours"},
	{ID: "c11", DocID: "kb", Text: "索引压缩把倒排表体积减半。index compression halves the posting list volume"},
	{ID: "c12", DocID: "kb", Text: "会话粘性让同一用户落到固定后端。sticky sessions pin one user to a fixed backend"},
	{ID: "c13", DocID: "kb", Text: "冷热分层把旧数据迁到廉价存储。tiered storage moves old data to cheaper disks"},
	{ID: "c14", DocID: "kb", Text: "慢查询日志记录超过阈值的语句。slow statements are logged past a threshold"},
	{ID: "c15", DocID: "kb", Text: "内存泄漏让堆使用量缓慢爬升。a memory leak makes heap usage climb slowly"},
	{ID: "c16", DocID: "kb", Text: "时钟漂移会破坏分布式快照的一致性。clock drift breaks snapshot consistency across nodes"},
	{ID: "c17", DocID: "kb", Text: "回源策略决定缓存未命中时的行为。the origin fetch policy handles cache misses"},
	{ID: "c18", DocID: "kb", Text: "批量压缩减少了网络往返次数。batch compression reduces network round trips"},
	{ID: "c19", DocID: "kb", Text: "租户隔离阻止跨客户的数据访问。tenant isolation blocks cross customer data access"},
	{ID: "c20", DocID: "kb", Text: "滚动重启保证服务全程可用。a rolling restart keeps the service available"},
	{ID: "c21", DocID: "kb", Text: "降级开关在依赖故障时切断非核心功能。the fallback switch disables minor features during outages"},
	{ID: "c22", DocID: "kb", Text: "延迟预算限制了每一跳的处理时间。the latency budget caps processing time per hop"},
	{ID: "c23", DocID: "kb", Text: "副本同步延迟过高会触发告警。replica sync lag raises an alert when too high"},
	{ID: "c24", DocID: "kb", Text: "权限审计记录每一次敏感操作。the permission audit logs every sensitive action"},
}

// annotatedQuery 是一条带人工标注的查询：want 是相关块 ID，空串表示标注为不可答。
type annotatedQuery struct {
	q    string
	want string
}

// 中文关键查询：短语是某块中文 run 的真子串，按词路径整 run 成词必然失配。
var zhKey = []annotatedQuery{
	{"向量数据库", "c01"}, {"幂等键", "c02"}, {"限流策略", "c03"}, {"缓存穿透", "c04"},
	{"消息队列", "c05"}, {"灰度发布", "c06"}, {"熔断器", "c07"}, {"分布式锁", "c08"},
	{"数据倾斜", "c09"}, {"日志采样", "c10"}, {"索引压缩", "c11"}, {"会话粘性", "c12"},
	{"冷热分层", "c13"},
}

// 英文关键查询：词原样出现在某块英文句中，三条路径都应命中。
var enKey = []annotatedQuery{
	{"vector index", "c01"}, {"idempotency key", "c02"}, {"rate limit", "c03"},
	{"cache miss", "c04"}, {"message broker", "c05"}, {"canary release", "c06"},
	{"circuit breaker", "c07"}, {"distributed lock", "c08"}, {"data skew", "c09"},
	{"log sampling", "c10"}, {"index compression", "c11"}, {"sticky sessions", "c12"},
	{"tiered storage", "c13"},
}

// 人工标注为不可答：生僻字与语料中不存在的字母组合。
var unanswerable = []annotatedQuery{{"燚龘", ""}, {"zenith", ""}}

// 两套工作负载：setA 中文占比 6/20=30%，setB 中文占比 14/20=70%。
var setA = append(append(append([]annotatedQuery{}, zhKey[:5]...), enKey[:13]...), unanswerable...)
var setB = append(append(append([]annotatedQuery{}, zhKey[:13]...), enKey[:5]...), unanswerable...)

func countEmpty(ix *Index, qs []annotatedQuery, tok func(string) []string) int {
	n := 0
	for _, q := range qs {
		if len(ix.search(q.q, 5, tok)) == 0 {
			n++
		}
	}
	return n
}

func indexStats(ix *Index) (postings, vocab int) {
	for _, tf := range ix.tf {
		postings += len(tf)
	}
	return postings, len(ix.df)
}

// TestGranularityEmptyRecall 逐条核对四组（30%/70% × 词/字）的空召与人工标注，
// 并以分流路径作对照；同时测量三条路径的索引规模。
func TestGranularityEmptyRecall(t *testing.T) {
	wordIx := newIndex(granCorpus, tokWord)
	charIx := newIndex(granCorpus, tokChar)
	routedIx := NewIndex(granCorpus) // terms：CJK 二元组 + 拉丁词

	// 逐条验证：标注可答的中文关键查询，按词必空召、按字与分流必命中。
	for _, q := range zhKey {
		if got := wordIx.search(q.q, 5, tokWord); len(got) != 0 {
			t.Errorf("按词路径中文查询 %q 应空召，实得 %d 条", q.q, len(got))
		}
		if got := charIx.search(q.q, 5, tokChar); len(got) == 0 {
			t.Errorf("按字路径中文查询 %q 应命中（标注相关块 %s）", q.q, q.want)
		}
		if got := routedIx.Search(q.q, 5); len(got) == 0 {
			t.Errorf("分流路径中文查询 %q 应命中（标注相关块 %s）", q.q, q.want)
		}
	}
	// 逐条验证：英文关键查询三条路径都应有结果。
	for _, q := range enKey {
		if len(wordIx.search(q.q, 5, tokWord)) == 0 {
			t.Errorf("按词路径英文查询 %q 不应空召", q.q)
		}
		if len(charIx.search(q.q, 5, tokChar)) == 0 {
			t.Errorf("按字路径英文查询 %q 不应空召", q.q)
		}
		if len(routedIx.Search(q.q, 5)) == 0 {
			t.Errorf("分流路径英文查询 %q 不应空召", q.q)
		}
	}
	// 不可答查询：按词与分流必须空召；按字对英文不可答会噪声命中（字母人人有）。
	if got := wordIx.search("燚龘", 5, tokWord); len(got) != 0 {
		t.Errorf("按词路径不可答中文应空召，实得 %d 条", len(got))
	}
	if got := charIx.search("燚龘", 5, tokChar); len(got) != 0 {
		t.Errorf("按字路径不可答中文应空召，实得 %d 条", len(got))
	}
	if got := routedIx.Search("燚龘", 5); len(got) != 0 {
		t.Errorf("分流路径不可答中文应空召，实得 %d 条", len(got))
	}
	if got := wordIx.search("zenith", 5, tokWord); len(got) != 0 {
		t.Errorf("按词路径不可答英文应空召，实得 %d 条", len(got))
	}
	if got := routedIx.Search("zenith", 5); len(got) != 0 {
		t.Errorf("分流路径不可答英文应空召，实得 %d 条", len(got))
	}
	if got := charIx.search("zenith", 5, tokChar); len(got) == 0 {
		t.Error("按字路径不可答英文应噪声命中（字母匹配），用于演示假召回")
	}

	// 四组空召计数 + 两组分流对照。
	type group struct {
		name string
		set  []annotatedQuery
		ix   *Index
		tok  func(string) []string
	}
	groups := []group{
		{"A 中文30%×按词", setA, wordIx, tokWord},
		{"B 中文30%×按字", setA, charIx, tokChar},
		{"C 中文70%×按词", setB, wordIx, tokWord},
		{"D 中文70%×按字", setB, charIx, tokChar},
		{"E 中文30%×分流", setA, routedIx, terms},
		{"F 中文70%×分流", setB, routedIx, terms},
	}
	want := map[string]int{
		"A 中文30%×按词": 7, "B 中文30%×按字": 1, "C 中文70%×按词": 15,
		"D 中文70%×按字": 1, "E 中文30%×分流": 2, "F 中文70%×分流": 2,
	}
	for _, g := range groups {
		got := countEmpty(g.ix, g.set, g.tok)
		if got != want[g.name] {
			t.Errorf("%s 空召=%d，期望 %d", g.name, got, want[g.name])
		}
		t.Logf("组%s: 空召 %d/%d = %.0f%%", g.name, got, len(g.set), 100*float64(got)/float64(len(g.set)))
	}

	// 索引规模：倒排项总数与词表大小。
	wp, wv := indexStats(wordIx)
	cp, cv := indexStats(charIx)
	rp, rv := indexStats(routedIx)
	t.Logf("索引规模 按词: postings=%d vocab=%d", wp, wv)
	t.Logf("索引规模 按字: postings=%d vocab=%d (膨胀 %.2fx)", cp, cv, float64(cp)/float64(wp))
	t.Logf("索引规模 分流: postings=%d vocab=%d (膨胀 %.2fx)", rp, rv, float64(rp)/float64(wp))
	if cp <= rp || rp <= wp {
		t.Errorf("倒排规模应为 按词<分流<按字，实得 %d / %d / %d", wp, rp, cp)
	}
}

// TestMixedQueryChineseInert 证明按词路径下混写查询里的中文段是死重：
// 删掉中文段后结果完全相同；分流路径下中文段能额外召到相关块。
func TestMixedQueryChineseInert(t *testing.T) {
	wordIx := newIndex(granCorpus, tokWord)
	routedIx := NewIndex(granCorpus)
	mixed := []struct {
		q, enOnly, zhWant string
	}{
		{"向量数据库 latency budget", "latency budget", "c01"},
		{"幂等键 rolling restart", "rolling restart", "c02"},
		{"熔断器 memory leak", "memory leak", "c07"},
		{"数据倾斜 tenant isolation", "tenant isolation", "c09"},
		{"日志采样 clock drift", "clock drift", "c10"},
		{"冷热分层 permission audit", "permission audit", "c13"},
	}
	ids := func(hits []model.Hit) string {
		var b strings.Builder
		for _, h := range hits {
			b.WriteString(h.Chunk.ID)
			b.WriteByte(',')
		}
		return b.String()
	}
	for _, m := range mixed {
		full := wordIx.search(m.q, 5, tokWord)
		stripped := wordIx.search(m.enOnly, 5, tokWord)
		if ids(full) != ids(stripped) {
			t.Errorf("按词路径 %q 与去掉中文后 %q 结果应一致：%q vs %q", m.q, m.enOnly, ids(full), ids(stripped))
		}
		if strings.Contains(ids(full), m.zhWant) {
			t.Errorf("按词路径 %q 不应召到中文相关块 %s", m.q, m.zhWant)
		}
		if got := ids(routedIx.Search(m.q, 24)); !strings.Contains(got, m.zhWant) {
			t.Errorf("分流路径 %q 应召到中文相关块 %s，实得 %s", m.q, m.zhWant, got)
		}
	}
}

// TestGranularityYields 实测各路径的「每字符倒排项」产出率，供可行域反解标定参数。
func TestGranularityYields(t *testing.T) {
	var cjk, latin int
	for _, c := range granCorpus {
		for _, r := range c.Text {
			switch {
			case r > 127:
				cjk++
			case unicode.IsLetter(r):
				latin++
			}
		}
	}
	total := cjk + latin
	pCJK := float64(cjk) / float64(total)
	t.Logf("语料字符: 中文 %d 拉丁 %d 中文占比 %.2f", cjk, latin, pCJK)
	for _, tc := range []struct {
		name string
		ix   *Index
	}{
		{"按词", newIndex(granCorpus, tokWord)},
		{"按字", newIndex(granCorpus, tokChar)},
		{"分流", NewIndex(granCorpus)},
	} {
		p, v := indexStats(tc.ix)
		t.Logf("%s: postings=%d vocab=%d 每字符倒排项=%.3f", tc.name, p, v, float64(p)/float64(total))
	}
}
