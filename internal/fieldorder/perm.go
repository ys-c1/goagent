package fieldorder

// Perm 是一条发射排列：p[k] 表示“线格式第 k 个槽位（0 基）里放的是规范
// 顺序中的第 p[k] 个字段”。p 是 0..n-1 的一个排列。
//
// 位置解析器把第 k 个槽绑定到规范字段 Keys[k]；而该槽真值属于 Fields[p[k]]。
// 因此字段 Keys[k] 被正确解析当且仅当 p[k] == k（不动点）。
type Perm []int

// IdentityPerm 返回恒等排列（顺序与契约规范顺序一致）。
func IdentityPerm(n int) Perm {
	p := make(Perm, n)
	for i := range p {
		p[i] = i
	}
	return p
}

// IncidentPerm 复现本次事故的发射顺序：结论字段（规范末位 n-1）被写到最前面，
// 其余字段整体后移一位。p = [n-1, 0, 1, ..., n-2] 是一个 n-循环，
// 对 n>=2 没有任何不动点，即错位排列（derangement），位置解析器 n 个字段全错。
func IncidentPerm(n int) Perm {
	p := make(Perm, n)
	p[0] = n - 1
	for k := 1; k < n; k++ {
		p[k] = k - 1
	}
	return p
}

// FixedPoints 返回不动点个数 #{k : p[k] == k}。
func FixedPoints(p Perm) int {
	c := 0
	for k, v := range p {
		if v == k {
			c++
		}
	}
	return c
}

// MismatchFields 返回错配字段槽位数 #{k : p[k] != k} = n - 不动点。
// 这正是位置解析器在该条记录上取错的字段数。
func MismatchFields(p Perm) int { return len(p) - FixedPoints(p) }

// MismatchRate 返回该排列的字段错配比例（错配槽位 / n）。
func MismatchRate(p Perm) float64 {
	if len(p) == 0 {
		return 0
	}
	return float64(MismatchFields(p)) / float64(len(p))
}

// Factorial 返回 n!（n<=12 时精确落在 int64；本工单最大 n=12）。
func Factorial(n int) int64 {
	r := int64(1)
	for i := 2; i <= n; i++ {
		r *= int64(i)
	}
	return r
}

// Derangements 返回 n 元错位排列数 !n（没有任何不动点的排列数）。
// 递推：D(0)=1, D(1)=0, D(n)=(n-1)(D(n-1)+D(n-2))。
func Derangements(n int) int64 {
	if n == 0 {
		return 1
	}
	if n == 1 {
		return 0
	}
	d0, d1 := int64(1), int64(0) // D(0), D(1)
	for i := 2; i <= n; i++ {
		d2 := int64(i-1) * (d1 + d0)
		d0, d1 = d1, d2
	}
	return d1
}

// Census 是对全部 n! 个发射排列的普查计数与比率。
//
// 关键恒等式（证明见 docs/field-order-parsing.md 第 2 节）：
//   - 每个位置 k 在 (n-1)! 个排列上是不动点，故 Σ_π fix(π) = n·(n-1)! = n!；
//   - 因而 Σ_π Mismatch(π) = n·n! − n! = (n−1)·n!，平均每条记录错配 n−1 个字段；
//   - 只有恒等排列整条记录全对，故记录级出错条数 = n! − 1；
//   - 全错（无不动点）的排列数 = !n。
type Census struct {
	N                  int     `json:"n"`
	Perms              int64   `json:"perms"`                // n!
	CorrectRecords     int64   `json:"correct_records"`      // 恒等排列：1
	WrongRecords       int64   `json:"wrong_records"`        // n! - 1（至少一个字段错）
	TotalFieldSlots    int64   `json:"total_field_slots"`    // n·n!
	TotalMismatchSlots int64   `json:"total_mismatch_slots"` // (n-1)·n!
	AllWrongRecords    int64   `json:"all_wrong_records"`    // !n（每个字段都错）
	MeanMismatchFields float64 `json:"mean_mismatch_fields"` // n-1
	MeanFieldRate      float64 `json:"mean_field_rate"`      // 1 - 1/n
	RecordWrongRate    float64 `json:"record_wrong_rate"`    // 1 - 1/n!
	AllWrongRate       float64 `json:"all_wrong_rate"`       // !n / n!
}

// CensusOf 用闭式恒等式计算普查结果（与 WalkCensus 的逐排列枚举互相校验）。
func CensusOf(n int) Census {
	nf := Factorial(n)
	perms := nf
	totalSlots := int64(n) * nf
	mismatchSlots := int64(n-1) * nf
	wrong := nf - 1
	allWrong := Derangements(n)
	return Census{
		N:                  n,
		Perms:              perms,
		CorrectRecords:     1,
		WrongRecords:       wrong,
		TotalFieldSlots:    totalSlots,
		TotalMismatchSlots: mismatchSlots,
		AllWrongRecords:    allWrong,
		MeanMismatchFields: float64(n - 1),
		MeanFieldRate:      1 - 1/float64(n),
		RecordWrongRate:    float64(wrong) / float64(perms),
		AllWrongRate:       float64(allWrong) / float64(perms),
	}
}

// WalkCensus 逐个枚举全部 n! 个排列，直接累计位置解析器的错配计数。
// 它不经过任何闭式公式，用来独立验证 CensusOf；n=12 时约 4.79 亿次迭代，
// 只在 CLI 显式开启 -walk-large 时运行；测试只对 n<=8 调用。
func WalkCensus(n int) Census {
	p := IdentityPerm(n)
	var perms, wrongRecs, mismatchSlots, allWrong int64
	for {
		fix := FixedPoints(p)
		mm := n - fix
		perms++
		mismatchSlots += int64(mm)
		if mm > 0 {
			wrongRecs++
		}
		if mm == n {
			allWrong++
		}
		if !nextPermutation(p) {
			break
		}
	}
	return Census{
		N:                  n,
		Perms:              perms,
		CorrectRecords:     perms - wrongRecs,
		WrongRecords:       wrongRecs,
		TotalFieldSlots:    int64(n) * perms,
		TotalMismatchSlots: mismatchSlots,
		AllWrongRecords:    allWrong,
		MeanMismatchFields: float64(mismatchSlots) / float64(perms),
		MeanFieldRate:      float64(mismatchSlots) / float64(int64(n)*perms),
		RecordWrongRate:    float64(wrongRecs) / float64(perms),
		AllWrongRate:       float64(allWrong) / float64(perms),
	}
}

// nextPermutation 把 p 原地改成字典序下一个排列；已是最大排列时返回 false。
// 与 stdlib 无关的经典实现，保证 WalkCensus 不依赖外部库。
func nextPermutation(p Perm) bool {
	n := len(p)
	i := n - 2
	for i >= 0 && p[i] >= p[i+1] {
		i--
	}
	if i < 0 {
		return false
	}
	j := n - 1
	for p[j] <= p[i] {
		j--
	}
	p[i], p[j] = p[j], p[i]
	for l, r := i+1, n-1; l < r; l, r = l+1, r-1 {
		p[l], p[r] = p[r], p[l]
	}
	return true
}

// RandomPerm 返回由种子与抽取序号确定性生成的随机排列（用于抽样日志；
// 同种子、同 draw 逐位可复现，不依赖全局 rand 状态）。
func RandomPerm(n int, seed int64, draw int) Perm {
	state := uint64(seed) ^ (uint64(draw)*0x9E3779B97F4A7C15 + 0xBF58476D1CE4E5B9)
	next := func() uint64 {
		// Knuth MMIX LCG 常数。
		state = state*6364136223846793005 + 1442695040888963407
		return state
	}
	p := IdentityPerm(n)
	for i := n - 1; i > 0; i-- {
		j := int((next() >> 33) % uint64(i+1))
		p[i], p[j] = p[j], p[i]
	}
	return p
}
