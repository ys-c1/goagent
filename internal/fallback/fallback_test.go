package fallback

import (
	"strings"
	"testing"

	"goagent/internal/model"
	"goagent/internal/retrieve"
)

func TestStrategySetCardinalityEqualsMethods(t *testing.T) {
	if got := SetSize(); got != 4 {
		t.Fatalf("兜底策略集合大小 = %d, want 4（四种可用澄清方式）", got)
	}
	ids := map[StrategyID]bool{}
	for _, s := range StrategySet {
		if s.Method == "" || s.Name == "" || s.Trigger == "" {
			t.Fatalf("策略元数据不完整: %+v", s)
		}
		if ids[s.ID] {
			t.Fatalf("策略 id 重复: %s", s.ID)
		}
		ids[s.ID] = true
	}
	for _, want := range []StrategyID{S1, S2, S3, S4} {
		if !ids[want] {
			t.Fatalf("缺少策略 %s", want)
		}
	}
}

func TestIsContentFree(t *testing.T) {
	free := []string{"怎么办", "咋整啊", "怎么弄", "如何是好", "帮帮忙", "在吗", "有人吗",
		"求解", "急", "！！！", "这可怎么办", "完全不会", "无从下手", "一头雾水",
		"搞不定啊", "弄不来", "不会用啊", "怎么操作来着", "谁来教教我", "求解答",
		"在线等", "挺急的", "咋办嘛", "这咋弄", "崩溃了"}
	for _, q := range free {
		if !IsContentFree(q) {
			t.Errorf("期望 %q 被判为无实词，实际词项 %v 实词 %v", q, retrieve.Terms(q), ContentTerms(q))
		}
	}
	loaded := []string{"如何重置登录密码", "怎么申请退款", "在线表格怎么删除重复项", "视频会议如何共享屏幕"}
	for _, q := range loaded {
		if IsContentFree(q) {
			t.Errorf("期望 %q 含实词，却被判为无实词", q)
		}
	}
}

func TestAnaphoraAndSynonym(t *testing.T) {
	if !HasAnaphora("那这个要多久能批下来？") {
		t.Error("应识别指代词")
	}
	if HasAnaphora("如何重置登录密码") {
		t.Error("规范问句不应判为指代")
	}
	exp := ExpandSynonyms("咋把表格里一模一样的行删掉")
	if exp == "咋把表格里一模一样的行删掉" {
		t.Error("同义词扩展未生效")
	}
	if !strings.Contains(exp, "删除重复项") || !strings.Contains(exp, "重复数据") {
		t.Errorf("扩展串缺少规范术语: %s", exp)
	}
}

func TestRoutePriority(t *testing.T) {
	chunks := []model.Chunk{
		{ID: "D003#0", DocID: "D003", Text: "忘记密码时在登录页点击忘记密码，输入手机号验证码即可重置新密码。"},
		{ID: "D054#0", DocID: "D054", Text: "选中列后点击数据菜单的删除重复项，可按多列组合判断重复数据并去重。"},
		{ID: "D097#0", DocID: "D097", Text: "开放 API 默认每分钟 600 次限流，超限返回 429，客户端应指数退避重试。"},
	}
	ix := retrieve.NewIndex(chunks)

	if d := Route("怎么办", "", ix); d.Strategy != S1 {
		t.Errorf("“怎么办” 应路由 S1，实际 %s（reason=%s）", d.Strategy, d.Reason)
	}
	if d := Route("那这个要多久？", "我上周提交的报销单一直没审批", ix); d.Strategy != S3 {
		t.Errorf("有历史+指代 应路由 S3，实际 %s", d.Strategy)
	}
	if d := Route("咋把表格里一模一样的行删掉", "", ix); d.Strategy != S4 {
		t.Errorf("同义口语 应路由 S4，实际 %s（hits=%v）", d.Strategy, d.SynonymHits)
	}
	// 领域外且无词面命中：天气类查询所有词项 df=0，top 分为 0 -> S2
	if d := Route("今天北京天气怎么样", "", ix); d.Strategy != S2 {
		t.Errorf("领域外弱命中 应路由 S2，实际 %s top=%.3f", d.Strategy, d.RawTopBM25)
	}
	// 强规范实词命中 -> DIRECT
	if d := Route("如何重置登录密码", "", ix); d.Strategy != Direct {
		t.Errorf("规范强命中 应 DIRECT，实际 %s top=%.3f reason=%s", d.Strategy, d.RawTopBM25, d.Reason)
	}
}

func TestBuildCardShape(t *testing.T) {
	ix := retrieve.NewIndex([]model.Chunk{
		{ID: "D054#0", DocID: "D054", Text: "删除重复项与重复数据去重操作说明。"},
	})
	cats := []CategoryStat{{ID: "account", Name: "账号与登录", Popular: 900}, {ID: "sheet", Name: "在线表格", Popular: 800}}
	docs := []CorpusDocInfo{{ID: "D054", Title: "删除重复项", Popular: 500}}

	c1 := BuildCard(Decision{Strategy: S1}, "怎么办", "", ix, cats, docs)
	if len(c1.Options) != 3 || c1.Options[0].Label != "账号与登录类问题" {
		t.Errorf("S1 卡片选项异常: %+v", c1.Options)
	}
	c4 := BuildCard(Route("咋把表格里一模一样的行删掉", "", ix), "咋把表格里一模一样的行删掉", "", ix, cats, docs)
	if c4.StrategyID != S4 || len(c4.Options) < 1 || c4.CandidateDocIDs[0] != "D054" {
		t.Errorf("S4 卡片候选异常: %+v", c4)
	}
	c3 := BuildCard(Decision{Strategy: S3, ExpandedQuery: "hist。q"}, "那这个呢", "我想清理重复数据", ix, cats, docs)
	if c3.ExpandedQuery == "" || len(c3.Options) != 2 {
		t.Errorf("S3 卡片异常: %+v", c3)
	}
}
