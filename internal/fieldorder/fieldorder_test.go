package fieldorder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goagent/internal/stream"
)

// 1. 闭式普查与逐排列枚举在 n<=8 上逐计数相等。
func TestCensusIdentitiesMatchWalk(t *testing.T) {
	for n := 1; n <= 8; n++ {
		c := CensusOf(n)
		w := WalkCensus(n)
		if c.Perms != Factorial(n) || c.Perms != w.Perms {
			t.Fatalf("n=%d 排列数错: formula=%d walk=%d fact=%d", n, c.Perms, w.Perms, Factorial(n))
		}
		if c.WrongRecords != w.WrongRecords || c.WrongRecords != Factorial(n)-1 {
			t.Fatalf("n=%d 记录错配条数: census=%d walk=%d want=%d", n, c.WrongRecords, w.WrongRecords, Factorial(n)-1)
		}
		wantSlots := int64(n-1) * Factorial(n)
		if c.TotalMismatchSlots != wantSlots || c.TotalMismatchSlots != w.TotalMismatchSlots {
			t.Fatalf("n=%d 字段错配槽位: census=%d walk=%d want=%d", n, c.TotalMismatchSlots, w.TotalMismatchSlots, wantSlots)
		}
		if c.AllWrongRecords != Derangements(n) || c.AllWrongRecords != w.AllWrongRecords {
			t.Fatalf("n=%d 全错排列数: census=%d walk=%d derange=%d", n, c.AllWrongRecords, w.AllWrongRecords, Derangements(n))
		}
		if got := c.MeanFieldRate; absFloat(got-(1-1/float64(n))) > 1e-12 {
			t.Fatalf("n=%d 平均字段错配率=%v want %v", n, got, 1-1/float64(n))
		}
	}
}

// 2. 关键错位排列数（报告引用的数字必须逐位正确）。
func TestDerangementConstants(t *testing.T) {
	cases := map[int]int64{4: 9, 6: 265, 8: 14833, 12: 176214841}
	for n, want := range cases {
		if got := Derangements(n); got != want {
			t.Fatalf("!%d = %d, want %d", n, got, want)
		}
	}
	if Factorial(12) != 479001600 {
		t.Fatalf("12! = %d", Factorial(12))
	}
	c4, c12 := CensusOf(4), CensusOf(12)
	if c4.WrongRecords != 23 || c4.TotalMismatchSlots != 72 {
		t.Fatalf("n=4 普查计数异常: %+v", c4)
	}
	if c12.WrongRecords != 479001599 || c12.TotalMismatchSlots != 5269017600 {
		t.Fatalf("n=12 普查计数异常: %+v", c12)
	}
	if absFloat(c4.MeanFieldRate-0.75) > 1e-12 || absFloat(c12.MeanFieldRate-11.0/12) > 1e-12 {
		t.Fatalf("比率异常: n4=%v n12=%v", c4.MeanFieldRate, c12.MeanFieldRate)
	}
}

// 3. 事故排列（结论先行循环移位）对 n=4 与 n=12 都是无不动点的 n-循环。
func TestIncidentRotationIsDerangement(t *testing.T) {
	for _, n := range []int{4, 6, 8, 12} {
		p := IncidentPerm(n)
		if len(p) != n || MismatchFields(p) != n || FixedPoints(p) != 0 {
			t.Fatalf("n=%d 事故排列不是全错错位排列: %v mismatch=%d", n, p, MismatchFields(p))
		}
	}
	p4 := IncidentPerm(4)
	want4 := Perm{3, 0, 1, 2}
	if !permEqual(p4, want4) {
		t.Fatalf("n=4 事故排列=%v want %v", p4, want4)
	}
	p12 := IncidentPerm(12)
	if p12[0] != 11 || p12[11] != 10 {
		t.Fatalf("n=12 事故循环边界错: %v", p12)
	}
}

// 4. 事故回放：位置解析全错、名字解析全对——四组逐一验证，含工单两个示例。
func TestIncidentPositionalFailsNamedSurvives(t *testing.T) {
	for _, g := range DefaultGroups() {
		p := IncidentPerm(g.N)
		pg, assign, posData, err := ParseAndGradePositional(g, p)
		if err != nil {
			t.Fatal(err)
		}
		if pg.Mismatch != g.N || pg.Correct != 0 || !pg.RecordWrong {
			t.Fatalf("%s 事故位置解析应全错: %+v", g.ID, pg)
		}
		if len(assign) != g.N {
			t.Fatalf("%s 逐槽行数=%d want %d", g.ID, len(assign), g.N)
		}
		// 第 1 槽：位置解析器绑定规范首键 Fields[0]（G1 是 citations），
		// 但事故排列把末位 conclusion 发射到了槽 1 —— 首行即错配。
		if assign[0].ParserKey != g.Fields[0].Key ||
			assign[0].EmittedKey != g.Fields[g.N-1].Key || assign[0].OK {
			t.Fatalf("%s 逐槽对照首行异常: %+v", g.ID, assign[0])
		}
		ng, namedData, err := ParseAndGradeNamed(g, p)
		if err != nil {
			t.Fatal(err)
		}
		if ng.Mismatch != 0 || ng.Correct != g.N || ng.RecordWrong {
			t.Fatalf("%s 事故名字解析应全对: %+v", g.ID, ng)
		}
		// 名字线文本必须真的以 {"conclusion":... 开头（“结论写在前面”的字面证据）。
		if g.Anchor && !strings.HasPrefix(string(namedData), `{"conclusion":`) {
			t.Fatalf("%s 名字线未以 conclusion 开头: %s", g.ID, namedData[:40])
		}
		_ = posData
	}
}

//  5. n=4 全 24 排列：位置解析的错配数逐排列等于排列非不动点数；
//     名字解析在所有排列下全对（顺序免疫的穷尽证明，小 n 可枚举）。
func TestN4AllPermutationsParserSemantics(t *testing.T) {
	g, _ := GroupByID(DefaultGroups(), "G1")
	p := IdentityPerm(4)
	checked := 0
	for {
		pg, _, _, err := ParseAndGradePositional(g, p)
		if err != nil {
			t.Fatal(err)
		}
		if pg.Mismatch != MismatchFields(p) {
			t.Fatalf("排列 %v: 解析错配 %d != 排列错配 %d", p, pg.Mismatch, MismatchFields(p))
		}
		ng, _, err := ParseAndGradeNamed(g, p)
		if err != nil {
			t.Fatal(err)
		}
		if ng.Mismatch != 0 {
			t.Fatalf("名字解析对排列 %v 出现错配: %+v", p, ng)
		}
		checked++
		if !nextPermutation(p) {
			break
		}
	}
	if checked != 24 {
		t.Fatalf("只枚举了 %d 个排列", checked)
	}
}

// 6. 体积模型：名字格式严格更大，开销等于 Σ(len(key)+3)，曲线关于 n 线性。
func TestSizeModelLinear(t *testing.T) {
	for _, g := range DefaultGroups() {
		s := MeasureSize(g)
		if s.NamedBytes <= s.PositionalBytes {
			t.Fatalf("%s 名字格式不应更小: pos=%d named=%d", g.ID, s.PositionalBytes, s.NamedBytes)
		}
		if s.NameOverheadBytes != s.NameCostAnalytic {
			t.Fatalf("%s 开销 %d != 解析名成本 %d", g.ID, s.NameOverheadBytes, s.NameCostAnalytic)
		}
	}
	g4, _ := GroupByID(DefaultGroups(), "G4")
	s4 := MeasureSize(g4)
	if s4.NameOverheadBytes != 164 {
		t.Fatalf("G4 名字开销=%d, want 164（Σ键长128+3*12）", s4.NameOverheadBytes)
	}
	g1, _ := GroupByID(DefaultGroups(), "G1")
	s1 := MeasureSize(g1)
	if s1.NameOverheadBytes != 50 {
		t.Fatalf("G1 名字开销=%d, want 50（Σ键长38+3*4）", s1.NameOverheadBytes)
	}
	curve := SizeCurve(12, 10, 20)
	for _, pt := range curve {
		if pt.OverheadBytes != pt.N*(10+3) {
			t.Fatalf("曲线 n=%d 开销 %d 非线性", pt.N, pt.OverheadBytes)
		}
	}
	if curve[3].OverheadBytes != 52 || curve[11].OverheadBytes != 156 {
		t.Fatalf("曲线锚点错: n4=%d n12=%d", curve[3].OverheadBytes, curve[11].OverheadBytes)
	}
}

//  7. 日志写出 -> 磁盘回读 -> 核对表：普查计数必须 exact-match，
//     G1/G2 全量试次的试次占比偏差必须为 0，名字试次零错配。
func TestLogWriteAndReconcileRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Samples = 37
	bundle := Build(cfg)
	dir := t.TempDir()
	path := filepath.Join(dir, "parse_log.jsonl")
	if err := WriteJSONL(path, bundle.Log); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		t.Fatalf("日志未写出: %v", err)
	}
	recon, err := ReconcileLogFile(path, DefaultGroups())
	if err != nil {
		t.Fatal(err)
	}
	if len(recon) != 4 {
		t.Fatalf("核对行=%d want 4", len(recon))
	}
	for _, r := range recon {
		if r.CensusStatus != "exact-match" {
			t.Fatalf("%s 普查核对非 exact-match: %+v", r.GroupID, r)
		}
		if r.CountDeltaRecords != 0 || r.CountDeltaSlots != 0 || r.RateDeltaPP != 0 {
			t.Fatalf("%s 计数/比率偏差非零: %+v", r.GroupID, r)
		}
		if r.NamedTrialMismatch != 0 {
			t.Fatalf("%s 名字试次出现错配 %d", r.GroupID, r.NamedTrialMismatch)
		}
	}
	byID := map[string]ReconRow{}
	for _, r := range recon {
		byID[r.GroupID] = r
	}
	if byID["G1"].PosTrialRows != 24 || byID["G1"].TrialStatus != "exact" {
		t.Fatalf("G1 应全量 24 试次且 exact: %+v", byID["G1"])
	}
	if byID["G2"].PosTrialRows != 720 || byID["G2"].TrialStatus != "exact" {
		t.Fatalf("G2 应全量 720 试次且 exact: %+v", byID["G2"])
	}
	if byID["G3"].PosTrialRows != 37 || byID["G4"].PosTrialRows != 37 {
		t.Fatalf("抽样组数应为 37: G3=%d G4=%d", byID["G3"].PosTrialRows, byID["G4"].PosTrialRows)
	}
}

//  8. 删除任一组的保序约束：保序时位置解析全对，删除后事故排列全错；
//     名字解析始终全对。循环覆盖 G1..G4，即“删掉任一组都让位置解析器失效”。
func TestDeletionEveryGroupBreaksPositional(t *testing.T) {
	for _, g := range DefaultGroups() {
		idGrade, _, _, err := ParseAndGradePositional(g, IdentityPerm(g.N))
		if err != nil {
			t.Fatal(err)
		}
		if idGrade.Correct != g.N {
			t.Fatalf("%s 保序（恒等）时位置解析应全对", g.ID)
		}
		drop := IncidentPerm(g.N) // 删除保序约束后最不利但合法的排列
		pg, _, _, err := ParseAndGradePositional(g, drop)
		if err != nil {
			t.Fatal(err)
		}
		if pg.Mismatch != g.N {
			t.Fatalf("%s 删除保序后位置解析未全错: %+v", g.ID, pg)
		}
		ng, _, err := ParseAndGradeNamed(g, drop)
		if err != nil {
			t.Fatal(err)
		}
		if ng.Mismatch != 0 {
			t.Fatalf("%s 名字解析不应受删组影响", g.ID)
		}
	}
}

//  9. 与仓库真实解析器对接：internal/stream.ExtractJSON（api.ParseJSON 的底层）
//     本就是按名字解析的一类；对“结论先行”的 n=12 重排 JSON，它必须逐键取对。
func TestRepoStreamExtractJSONIsNameBasedAndOrderImmune(t *testing.T) {
	g4, _ := GroupByID(DefaultGroups(), "G4")
	_, namedData, _ := WireForPerm(g4, IncidentPerm(12))
	obj, err := stream.ExtractJSON("```json\n" + string(namedData) + "\n```")
	if err != nil {
		t.Fatalf("仓库 ExtractJSON 解析失败: %v", err)
	}
	for _, f := range g4.Fields {
		got, ok := obj[f.Key].(string)
		if !ok {
			t.Fatalf("键 %s 缺失或非字符串: %v", f.Key, obj[f.Key])
		}
		if got != f.Value {
			t.Fatalf("键 %s 取错: got=%q want=%q", f.Key, got, f.Value)
		}
	}
}

// 10. 确定性：同配置两次 Build 的抽样排列日志必须逐行一致。
func TestBuildDeterministic(t *testing.T) {
	c1 := Build(DefaultConfig())
	c2 := Build(DefaultConfig())
	if len(c1.Log) != len(c2.Log) {
		t.Fatalf("日志行数不一致 %d vs %d", len(c1.Log), len(c2.Log))
	}
	for i := range c1.Log {
		if c1.Log[i].PermLabel == "seeded-sample" && !permEqual(c1.Log[i].Perm, c2.Log[i].Perm) {
			t.Fatalf("第 %d 行抽样排列不确定: %v vs %v", i, c1.Log[i].Perm, c2.Log[i].Perm)
		}
	}
}

func permEqual(a, b Perm) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
