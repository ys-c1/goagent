package alias

import (
	"strings"
	"testing"
)

func mustDefaultResolver(t *testing.T) *Resolver {
	t.Helper()
	r, err := LoadDir(DefaultDictDir())
	if err != nil {
		t.Fatalf("加载默认词典失败: %v (dir=%s)", err, DefaultDictDir())
	}
	return r
}

// TestDefaultDictionaryShape 核对交付的两张分表：9 个共享实体、中英各 9 行。
func TestDefaultDictionaryShape(t *testing.T) {
	r := mustDefaultResolver(t)
	if got := r.Languages(); len(got) != 2 || got[0] != LangEN || got[1] != LangZH {
		t.Fatalf("应加载 en/zh 两张分表（排序后），实为 %v", got)
	}
	for _, lang := range []string{LangZH, LangEN} {
		tbl := r.Table(lang)
		if tbl == nil {
			t.Fatalf("缺少 %s 分表", lang)
		}
		if len(tbl.Entries) != 9 {
			t.Fatalf("%s 表应有 9 个实体条目，实为 %d", lang, len(tbl.Entries))
		}
	}
	zh := r.Table(LangZH)
	ids := map[string]bool{}
	for _, e := range zh.Entries {
		ids[e.ID] = true
	}
	if len(ids) != 9 {
		t.Fatalf("中文表应有 9 个不同实体 ID，实为 %d", len(ids))
	}
	for _, e := range r.Table(LangEN).Entries {
		if !ids[e.ID] {
			t.Fatalf("英文表实体 %s 在中文表中没有共享 ID，跨语种无法汇合", e.ID)
		}
	}
}

// TestBidirectionalLookup 每个别名正查到实体；每个规范名经反查兜底到同一实体；
// Forms 反查展开包含规范名与全部别名。
func TestBidirectionalLookup(t *testing.T) {
	r := mustDefaultResolver(t)
	for _, lang := range r.Languages() {
		for _, e := range r.Table(lang).Entries {
			// 规范名：正查别名索引里没有，必须走反查兜底。
			res, ok := r.Resolve(lang, e.Canonical)
			if !ok || res.EntityID != e.ID {
				t.Fatalf("%s/%s 规范名 %q 解析失败: %+v ok=%v", lang, e.ID, e.Canonical, res, ok)
			}
			if res.Via != ViaReverseFallback {
				t.Fatalf("%s/%s 规范名 %q 应走反查兜底，实为 %s", lang, e.ID, e.Canonical, res.Via)
			}
			// 每个别名：正查命中。
			for _, a := range e.Aliases {
				ar, ok := r.Resolve(lang, a)
				if !ok || ar.EntityID != e.ID {
					t.Fatalf("%s/%s 别名 %q 正查失败: %+v ok=%v", lang, e.ID, a, ar, ok)
				}
				if ar.Via != ViaForward {
					t.Fatalf("%s/%s 别名 %q 应走正查，实为 %s", lang, e.ID, a, ar.Via)
				}
			}
			forms := r.Forms(lang, e.ID)
			if len(forms) != 1+len(e.Aliases) || forms[0] != e.Canonical {
				t.Fatalf("%s/%s Forms 反查展开错误: %v", lang, e.ID, forms)
			}
		}
	}
}

// TestReverseFallbackRequired 显式验证：关闭反查兜底后规范写法解析不到实体，
// 开启后才能归并——否则规范写法永远以字面量另立节点。
func TestReverseFallbackRequired(t *testing.T) {
	r, err := New(
		&Table{Lang: LangZH, Entries: []Entry{
			{ID: "e1", Canonical: "幂等键", Aliases: []string{"幂等 Key"}},
		}},
		&Table{Lang: LangEN, Entries: []Entry{
			{ID: "e1", Canonical: "Idempotency-Key"},
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	// 中文别名：仅正查即可。
	if res, ok := r.ResolveForwardOnly(LangZH, "幂等 Key"); !ok || res.EntityID != "e1" {
		t.Fatalf("别名正查应命中: %+v ok=%v", res, ok)
	}
	// 中文规范名：仅正查落空（返回字面键、Known=false）。
	fwd, ok := r.ResolveForwardOnly(LangZH, "幂等键")
	if ok {
		t.Fatalf("仅正查不应命中规范名，实为 %+v", fwd)
	}
	if fwd.EntityID != Normalize("幂等键") {
		t.Fatalf("未命中时应以归一化字面量为节点 ID，实为 %q", fwd.EntityID)
	}
	// 完整双向解析：反查兜底把规范名拉回同一实体。
	full, ok := r.Resolve(LangZH, "幂等键")
	if !ok || full.EntityID != "e1" || full.Via != ViaReverseFallback {
		t.Fatalf("反查兜底应命中 e1: %+v ok=%v", full, ok)
	}
	// 英文表只有规范名（无别名）：没有反查兜底就完全无法并入共享 ID。
	enFwd, ok := r.ResolveForwardOnly(LangEN, "Idempotency-Key")
	if ok {
		t.Fatalf("英文规范名在仅正查模式不应命中: %+v", enFwd)
	}
	enFull, ok := r.Resolve(LangEN, "Idempotency-Key")
	if !ok || enFull.EntityID != "e1" {
		t.Fatalf("英文规范名应经英文分表反查并入 e1: %+v ok=%v", enFull, ok)
	}
}

// TestLanguageTablesAreSeparated 中英文写法不能跨表混查。
func TestLanguageTablesAreSeparated(t *testing.T) {
	r := mustDefaultResolver(t)
	// 英文写法在中文表中查不到。
	if res, ok := r.Resolve(LangZH, "Idempotency-Key"); ok {
		t.Fatalf("英文写法不应在中文分表命中: %+v", res)
	}
	// 中文写法在英文表中查不到。
	if res, ok := r.Resolve(LangEN, "幂等键"); ok {
		t.Fatalf("中文写法不应在英文分表命中: %+v", res)
	}
	// 语种自动检测仍会路由到正确分表。
	if res, ok := r.Resolve("", "幂等 Key"); !ok || res.Lang != LangZH || res.EntityID != "ent.idempotency-key" {
		t.Fatalf("自动语种检测+中文表解析失败: %+v ok=%v", res, ok)
	}
	if res, ok := r.Resolve("", "Webhook"); !ok || res.Lang != LangEN || res.EntityID != "ent.webhook" {
		t.Fatalf("自动语种检测+英文表解析失败: %+v ok=%v", res, ok)
	}
	// 跨语种汇合只能通过共享 ID 的 SiblingForms 显式进行。
	sib := r.SiblingForms("ent.idempotency-key")
	if len(sib[LangZH]) == 0 || len(sib[LangEN]) == 0 {
		t.Fatalf("共享 ID 应能取到两语种写法: %v", sib)
	}
}

// TestMatchMentionsAndExpand 验证自由文本 spotting 与两档查询扩展。
func TestMatchMentionsAndExpand(t *testing.T) {
	r := mustDefaultResolver(t)
	ms := r.MatchMentions("请问 幂等 Key 和 Idempotency-Key 是一回事吗")
	// 混排句子里中文表 spotting 到 幂等 Key；英文表 spotting 到 Idempotency-Key。
	ids := map[string]bool{}
	langs := map[string]bool{}
	for _, m := range ms {
		ids[m.EntityID] = true
		langs[m.Lang] = true
	}
	if !ids["ent.idempotency-key"] || !langs[LangZH] || !langs[LangEN] {
		t.Fatalf("应在两张分表分别 spotting 到旗舰实体: %+v", ms)
	}

	// 纯中文查询：同语种扩展只补中文表写法。
	same := r.ExpandQuery("幂等键有什么用", false)
	if !strings.Contains(same, "幂等 Key") {
		t.Fatalf("同语种扩展应补入中文别名: %s", same)
	}
	if strings.Contains(same, "Idempotency-Key") {
		t.Fatalf("同语种扩展不应混入英文分表写法: %s", same)
	}
	// 跨语种扩展经共享 ID 补英文写法。
	cross := r.ExpandQuery("幂等键有什么用", true)
	if !strings.Contains(cross, "Idempotency-Key") {
		t.Fatalf("跨语种扩展应经共享 ID 补入英文写法: %s", cross)
	}
}

// TestDetectLang 覆盖文字系统判断。
func TestDetectLang(t *testing.T) {
	cases := map[string]string{
		"幂等键":             LangZH,
		"幂等 Key":          LangZH,
		"Idempotency-Key": LangEN,
		"HTTP 429":        LangEN,
		"Webhook":         LangEN,
	}
	for in, want := range cases {
		if got := DetectLang(in); got != want {
			t.Fatalf("DetectLang(%q)=%q want %q", in, got, want)
		}
	}
	if got := DetectLang("429"); got != "" {
		t.Fatalf("纯数字无文字系统，应返回空，实为 %q", got)
	}
}

// TestNewRejectsBadTables 校验词典构造期冲突。
func TestNewRejectsBadTables(t *testing.T) {
	if _, err := New(&Table{Lang: LangZH}); err == nil {
		t.Fatal("空表应报错")
	}
	if _, err := New(
		&Table{Lang: LangZH, Entries: []Entry{{ID: "e1", Canonical: "a"}}},
		&Table{Lang: LangZH, Entries: []Entry{{ID: "e2", Canonical: "b"}}},
	); err == nil {
		t.Fatal("重复语种分表应报错")
	}
	if _, err := New(&Table{Lang: LangZH, Entries: []Entry{
		{ID: "e1", Canonical: "幂等键", Aliases: []string{"幂等键"}},
	}}); err == nil {
		t.Fatal("别名与规范名同键应报错")
	}
}
