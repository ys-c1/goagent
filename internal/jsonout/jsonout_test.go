package jsonout

import (
	"errors"
	"fmt"
	"testing"
)

// 固定样本：一句“好的”开头、再贴代码块——审稿意见里的原事故。
const (
	payload  = `{"qid":"Q1","answer":"ok"}`
	preamble = "好的，结果如下。\n"
	epilogue = "\n以上，请核对。"
)

func fenced(body string) string { return "```json\n" + body + "\n```" }

// TestStrictRequiresWholeJSON 证明严格解析要求整段就是 JSON：
// 任何前后缀（含围栏）都会让它失败，只有空白不算前后缀。
func TestStrictRequiresWholeJSON(t *testing.T) {
	ok := []string{
		payload,
		"\n\t " + payload + " \n",
		"{\n  \"qid\": \"Q1\",\n  \"answer\": \"ok\"\n}\n",
	}
	for _, s := range ok {
		obj, err := Strict(s)
		if err != nil || obj["qid"] != "Q1" {
			t.Fatalf("裸 JSON（含前后空白）应通过：%q -> %v %v", s, obj, err)
		}
	}

	bad := []string{
		preamble + payload,
		payload + epilogue,
		preamble + payload + epilogue,
		fenced(payload),
		preamble + fenced(payload) + epilogue,
		"\ufeff" + payload, // BOM 不是 JSON 空白
	}
	for _, s := range bad {
		if _, err := Strict(s); err == nil {
			t.Fatalf("严格解析不应接受带包裹的输入：%q", s)
		}
	}
}

// TestLegacyStripsWraps 证明宽松（原 ExtractJSON 的等价实现）能剥掉围栏与说明。
func TestLegacyStripsWraps(t *testing.T) {
	cases := []string{
		fenced(payload),
		preamble + fenced(payload),
		preamble + fenced(payload) + epilogue,
		preamble + payload,
		payload + epilogue,
		preamble + payload + epilogue,
	}
	for _, s := range cases {
		obj, err := Legacy(s)
		if err != nil || obj["qid"] != "Q1" {
			t.Fatalf("宽松解析应剥掉包裹并取到真结果：%q -> %v %v", s, obj, err)
		}
	}
}

// TestSameInputOpposite 是“两条要求相反”的最小对照。
func TestSameInputOpposite(t *testing.T) {
	// 同一段“说明 + 裸 JSON”：严格必失败，宽松必成功。容忍度方向相反。
	s := preamble + payload
	if _, err := Strict(s); err == nil {
		t.Fatal("严格解析不应接受带说明的输入")
	}
	if obj, err := Legacy(s); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("宽松解析应接受带说明的输入：%v %v", obj, err)
	}

	// 说明里带花括号：严格失败、宽松失败（切片跨越说明与载荷）、容错成功。
	braces := `格式示意 {"x":1}，真结果如下：` + "\n" + payload
	if _, err := Strict(braces); err == nil {
		t.Fatal("严格解析不应接受带说明的输入")
	}
	if _, err := Legacy(braces); err == nil {
		t.Fatal("宽松解析把说明里的花括号与载荷圈进同一段，应解码失败")
	}
	if obj, err := Tolerant(braces); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("容错解析应取到真载荷：%v %v", obj, err)
	}
}

// TestLegacyFalseAccept 证明宽松会误收正文里的花括号：真结果缺失（例如流被截断）时，
// 说明里的示例对象会被当成结果安静返回。
func TestLegacyFalseAccept(t *testing.T) {
	truncated := `好的，格式示意 {"qid":"示例","answer":"example"}，真结果如下：`
	obj, err := Legacy(truncated)
	if err != nil {
		t.Fatalf("宽松解析会把示例当成载荷，竟然失败了：%v", err)
	}
	if obj["qid"] == "Q1" {
		t.Fatalf("本例没有真结果，不应返回 Q1：%v", obj)
	}
	if obj["qid"] != "示例" {
		t.Fatalf("应演示误收示例对象，实际：%v", obj)
	}

	// 同样是“宽松”，换一种对象选择策略（取第一个能解码的对象）会在真结果
	// 存在时仍然误收示例——说明“宽松”本身不是一个定义。
	withPayload := `格式示意 {"qid":"示例"}，真结果如下：` + "\n" + payload
	first, err := FirstBalanced(withPayload)
	if err != nil || first["qid"] != "示例" {
		t.Fatalf("取第一个对象的宽松策略应误收示例：%v %v", first, err)
	}
	// 取最后一个对象的策略则会在示例跟在后头时误收示例。
	last, err := LastBalanced(payload + "\n补充格式：{\"qid\":\"示例\"}")
	if err != nil || last["qid"] != "示例" {
		t.Fatalf("取最后一个对象的宽松策略应误收示例：%v %v", last, err)
	}
	// 结构化的容错解析在同一输入上取到真结果。
	got, err := Tolerant(withPayload)
	if err != nil || got["qid"] != "Q1" {
		t.Fatalf("容错解析应取较长的真载荷：%v %v", got, err)
	}
}

// TestProseExampleOnlyUnfixable 记录语法解析的边界：真结果完全缺失、只剩说明里的
// 一个合法示例对象时，任何只看语法的解析器都无法判定它不是结果。这类误收必须
// 由 schema/字段校验兜底，不能靠包裹规则解决。
func TestProseExampleOnlyUnfixable(t *testing.T) {
	only := `格式示意 {"qid":"示例"}`
	obj, err := Tolerant(only)
	if err != nil {
		t.Fatalf("只有示例对象时语法上仍可解析：%v", err)
	}
	if obj["qid"] != "示例" {
		t.Fatalf("语法解析只能拿到示例本身：%v", obj)
	}
}

// TestRuleCountEqualsFormCount 规则数等于允许出现的包裹形式数。
func TestRuleCountEqualsFormCount(t *testing.T) {
	forms := Forms()
	rules := Rules()
	if FormatCount != 5 || FenceStates != 2 {
		t.Fatalf("格式数应为 5、围栏状态应为 2")
	}
	if len(forms) != 10 {
		t.Fatalf("包裹形式应为 5×2=10，实际 %d", len(forms))
	}
	if len(rules) != len(forms) {
		t.Fatalf("规则数 %d 应等于包裹形式数 %d", len(rules), len(forms))
	}
	seen := map[string]bool{}
	for i, r := range rules {
		if r.Form != forms[i] {
			t.Fatalf("规则 %s 未与形式一一对应：%v vs %v", r.ID, r.Form, forms[i])
		}
		if seen[r.ID] {
			t.Fatalf("规则 ID 重复：%s", r.ID)
		}
		seen[r.ID] = true
	}
}

// TestEveryFormHasExactlyOneRule 十种包裹形式各命中一条规则，且判定互斥。
func TestEveryFormHasExactlyOneRule(t *testing.T) {
	inner := payload
	prose := "好的，结果如下。\n"
	bracesPrefix := `示意 {"x":1} 如下。`
	inputs := map[Form]string{
		{FormatBare, false}:   inner,
		{FormatBare, true}:    fenced(inner),
		{FormatPrefix, false}: prose + inner,
		{FormatPrefix, true}:  prose + fenced(inner),
		{FormatSuffix, false}: inner + "\n" + epilogue,
		{FormatSuffix, true}:  fenced(inner) + epilogue,
		{FormatBoth, false}:   prose + inner + epilogue,
		{FormatBoth, true}:    prose + fenced(inner) + epilogue,
		{FormatBraces, false}: bracesPrefix + inner,
		{FormatBraces, true}:  bracesPrefix + "\n" + fenced(inner),
	}

	for f, in := range inputs {
		lay, err := Analyze(in)
		if err != nil {
			t.Fatalf("%s 应能分析：%v", f, err)
		}
		if got := lay.Classify(); got != f.Format {
			t.Fatalf("%s 归类为 %s", f, got.Code())
		}
		want, ok := RuleFor(f)
		if !ok {
			t.Fatalf("%s 没有对应规则", f)
		}
		hits := 0
		for _, r := range Rules() {
			if r.Accept(lay) {
				hits++
				if r.ID != want.ID {
					t.Fatalf("%s 命中了错误规则 %s", f, r.ID)
				}
			}
		}
		if hits != 1 {
			t.Fatalf("%s 命中 %d 条规则，应恰好 1 条", f, hits)
		}
		obj, rule, err := TolerantWithRule(in)
		if err != nil || rule.ID != want.ID || obj["qid"] != "Q1" {
			t.Fatalf("%s 解析失败：rule=%v obj=%v err=%v", f, rule, obj, err)
		}
	}
}

// TestGroupComposition 四个分组由“围栏有无 × 说明有无”划分，共 10 个形式。
func TestGroupComposition(t *testing.T) {
	count := map[Group]int{}
	for _, f := range Forms() {
		count[f.Group()]++
	}
	want := map[Group]int{
		GroupBare: 1, GroupProse: 4, GroupFence: 1, GroupProseFence: 4,
	}
	for _, g := range AllGroups {
		if count[g] != want[g] {
			t.Fatalf("%s 形式数 %d，应为 %d", g, count[g], want[g])
		}
	}
	if len(AllGroups) != 4 {
		t.Fatalf("分组应为 4 个")
	}
}

// TestOutOfRuleRejected 允许形式之外的输入一律拒绝，并给出结构化原因。
func TestOutOfRuleRejected(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		reason Reason
	}{
		{"空文本", "   ", ReasonEmpty},
		{"围栏内有说明", "```json\n好的\n" + payload + "\n```", ReasonInnerProse},
		{"围栏未闭合", "```json\n" + payload, ReasonFenceClose},
		{"多余围栏", fenced(payload) + "\n```text\nx\n```", ReasonExtraFence},
		{"没有对象", "只有说明，没有对象。", ReasonNoPayload},
		{"坏对象", `{"qid":"Q1",`, ReasonNoPayload},
		{"围栏未闭合", "```json\n" + payload, ReasonFenceClose},
	}
	for _, c := range cases {
		_, err := Tolerant(c.in)
		var pe *ParseError
		if !errors.As(err, &pe) {
			t.Fatalf("%s 应返回 *ParseError：%v", c.name, err)
		}
		if pe.Reason != c.reason {
			t.Fatalf("%s 归因 %s，应为 %s", c.name, pe.Reason, c.reason)
		}
	}
}

// TestTieBreakTakesLast 说明里的示例与载荷并列时，按“载荷在后”的约定取最后
// 一个，并在 Layout.Tied 上标记发生过并列——调用方必须用 schema 兜底。
func TestTieBreakTakesLast(t *testing.T) {
	// 较短的说明示例不干扰：取更长的真载荷。
	small := `格式 {"x":1} 结果 ` + payload
	obj, err := Tolerant(small)
	if err != nil || obj["qid"] != "Q1" {
		t.Fatalf("较短的说明示例不应干扰：%v %v", obj, err)
	}

	// 等长并列：取最后一个，并置 Tied。
	withExample := `格式示意 {"qid":"示例","answer":"429"} 真结果：` + payload
	lay, err := Analyze(withExample)
	if err != nil {
		t.Fatalf("等长并列应能按位置约定选出载荷：%v", err)
	}
	if !lay.Tied {
		t.Fatal("并列时应置 Tied")
	}
	if lay.Value["qid"] != "Q1" {
		t.Fatalf("约定取最后一个对象，应得真载荷：%v", lay.Value)
	}

	// 反过来写（先结果后示例）时同一约定会选错，这是语法层的已知边界。
	reversed := payload + ` 之后是格式示例 {"qid":"示例","answer":"429"}`
	if got, err := Tolerant(reversed); err != nil || got["qid"] != "示例" {
		t.Fatalf("先结果后示例时应选错（已知边界），实际 %v %v", got, err)
	}
}

// TestStringBraceIgnored 字符串内的花括号不参与配平。
func TestStringBraceIgnored(t *testing.T) {
	s := `{"qid":"Q1","note":"用 {x} 做占位"}`
	if obj, err := Tolerant(s); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("字符串内花括号不应干扰：%v %v", obj, err)
	}
}

// TestNestedNotAmbiguous 真结果里的嵌套对象被外层包含，不构成歧义。
func TestNestedNotAmbiguous(t *testing.T) {
	s := `{"qid":"Q1","meta":{"cite":["kb#1"]},"n":2}`
	if obj, err := Tolerant(s); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("嵌套对象不应算歧义：%v %v", obj, err)
	}
}

// TestEveryRuleIDStable 固化 R01..R10 与形式的对应关系，供报告引用。
func TestEveryRuleIDStable(t *testing.T) {
	want := []string{
		"F1/无围栏", "F2/无围栏", "F3/无围栏", "F4/无围栏", "F5/无围栏",
		"F1/有围栏", "F2/有围栏", "F3/有围栏", "F4/有围栏", "F5/有围栏",
	}
	for i, r := range Rules() {
		if got := r.Form.Code(); got != want[i] {
			t.Fatalf("R%02d 绑定 %s，应为 %s", i+1, got, want[i])
		}
	}
}

// TestFenceInProseLine 说明文字里引用 ```json 只是行内文本，不能当围栏。
// 这是真实提示词里最常见的元描述（“请把对象放进 ```json 代码块”）。
func TestFenceInProseLine(t *testing.T) {
	s := "请把对象放进 ```json 代码块。\n" + payload
	lay, err := Analyze(s)
	if err != nil {
		t.Fatalf("行内围栏字面量不应被当成围栏：%v", err)
	}
	if lay.Fence {
		t.Fatal("应判为无围栏")
	}
	if lay.Classify() != FormatPrefix {
		t.Fatalf("应归为 F2 前缀说明，实际 %s", lay.Classify().Code())
	}
	if obj, err := Tolerant(s); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("应能取到载荷：%v %v", obj, err)
	}
}

// TestFenceInSuffixProse 围栏之后的说明里提到围栏字样，仍算后缀说明。
func TestFenceInSuffixProse(t *testing.T) {
	s := fenced(payload) + "\n结果已放进 ```json 代码块。"
	lay, err := Analyze(s)
	if err != nil {
		t.Fatalf("后缀里的围栏字面量不应干扰：%v", err)
	}
	if !lay.Fence || lay.Classify() != FormatSuffix {
		t.Fatalf("应为 F3/有围栏，实际 %s/围栏=%v", lay.Classify().Code(), lay.Fence)
	}
}

// TestIncident 把审稿意见里的原事故写成一条端到端断言。
func TestIncident(t *testing.T) {
	incident := "好的，结果如下：\n```json\n" + payload + "\n```"
	if _, err := Strict(incident); err == nil {
		t.Fatal("事故输入在严格解析下应抛错")
	}
	if obj, err := Legacy(incident); err != nil || obj["qid"] != "Q1" {
		t.Fatalf("宽松解析应能剥掉这句说明和围栏：%v %v", obj, err)
	}
	obj, rule, err := TolerantWithRule(incident)
	if err != nil || rule.ID != "R07" || obj["qid"] != "Q1" {
		t.Fatalf("容错解析应命中 R07（F2/有围栏）：rule=%v obj=%v err=%v", rule, obj, err)
	}
}

func ExampleRules() {
	for _, r := range Rules() {
		fmt.Println(r.ID, r.Form.Code(), r.Form.Group())
	}
}
