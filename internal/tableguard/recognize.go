package tableguard

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	reIDLike  = regexp.MustCompile(`^[A-Za-z]{1,4}[-_]?\d{1,5}$`)
	reInt     = regexp.MustCompile(`^-?\d+$`)
	reCJKOnly = regexp.MustCompile(`^[\p{Han}]{1,6}$`)
	reKVKey   = regexp.MustCompile(`([\p{Han}A-Za-z0-9_]+)\s*=`)
	reJSONKey = regexp.MustCompile(`"([^"\\]+)"\s*:`)
)

// OfflineGuessChunk 是一个不调用模型的确定性“列重建”策略，作为
// 真实模型评测的可复现对照：
//   - 块内若有表头/分隔线、JSON 键、KV 键或 CSV 表头，直接读出列名
//     （保护手法下必走此路径，等价于结构自描述带来的零错认）；
//   - 否则对裸数据行做类型签名投票，按 ID/整数/CJK 分类，
//     两个整数列按中位数大小猜测“库存/单价”——值域重叠时必然有概率认错。
func OfflineGuessChunk(text string) []string {
	if g := guessFromMDHeader(text); g != nil {
		return g
	}
	if g := guessFromJSONL(text); g != nil {
		return g
	}
	if g := guessFromKV(text); g != nil {
		return g
	}
	if g := guessFromCSVHeader(text); g != nil {
		return g
	}
	return guessByTypeVoting(text)
}

// guessFromMDHeader：找到分隔线，其上行即表头。
func guessFromMDHeader(text string) []string {
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		if isSeparatorLine(ln) && i > 0 {
			hdr := strings.TrimSpace(lines[i-1])
			if strings.Contains(hdr, "|") {
				cells := splitPipeCells(hdr)
				if len(cells) >= 2 {
					return cells
				}
			}
		}
	}
	return nil
}

// guessFromCSVHeader：首行无管道、含逗号且字段均为短标签
// （排除 JSON 行：JSON 含 { } " : 等字符）。
func guessFromCSVHeader(text string) []string {
	first := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if strings.Contains(first, "|") || !strings.Contains(first, ",") {
		return nil
	}
	for _, bad := range []string{"{", "}", "\"", ":", "=", "[", "]"} {
		if strings.Contains(first, bad) {
			return nil
		}
	}
	fields := strings.Split(first, ",")
	if len(fields) < 2 {
		return nil
	}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || reInt.MatchString(f) || RuneLen(f) > 12 {
			return nil
		}
	}
	return trimAll(fields)
}

// guessFromKV：从第一条记录的 key=value 中按出现顺序取列名。
func guessFromKV(text string) []string {
	for _, ln := range strings.Split(text, "\n") {
		if !strings.Contains(ln, "=") || !strings.Contains(ln, "[R") {
			continue
		}
		matches := reKVKey.FindAllStringSubmatch(ln, -1)
		if len(matches) >= 2 {
			keys := make([]string, 0, len(matches))
			for _, m := range matches {
				k := strings.TrimSpace(m[1])
				// 跳过记录前缀里的 [R01] 之类：键不会是纯 R+数字形式。
				if strings.HasPrefix(k, "R") && isDigits(k[1:]) {
					continue
				}
				keys = append(keys, k)
			}
			if len(keys) >= 2 {
				return keys
			}
		}
	}
	return nil
}

// guessFromJSONL：从第一个 JSON 行按出现顺序取键。
func guessFromJSONL(text string) []string {
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "{") {
			continue
		}
		matches := reJSONKey.FindAllStringSubmatch(ln, -1)
		if len(matches) >= 2 {
			keys := make([]string, 0, len(matches))
			for _, m := range matches {
				keys = append(keys, m[1])
			}
			return keys
		}
	}
	return nil
}

// colSignature 记录一个位置上各值的类型投票。
type colSignature struct {
	idLike   int
	intLike  int
	cjkLike  int
	n        int
	values   []int // 整数列的值，用于中位数启发
}

func guessByTypeVoting(text string) []string {
	// 推断列数：管道行字段数的众数。
	fieldCounts := map[int]int{}
	var rows [][]string
	for _, ln := range strings.Split(text, "\n") {
		if !strings.Contains(ln, "|") || isSeparatorLine(ln) {
			continue
		}
		cells := splitPipeCells(ln)
		if len(cells) < 2 {
			continue
		}
		fieldCounts[len(cells)]++
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return []string{"列1", "列2", "列3", "列4"}
	}
	c := 0
	best := 0
	for n, cnt := range fieldCounts {
		if cnt > best {
			best, c = cnt, n
		}
	}
	sigs := make([]colSignature, c)
	for _, cells := range rows {
		if len(cells) != c {
			continue // 残行/撕裂行不参与投票
		}
		for p, v := range cells {
			sigs[p].n++
			v = strings.TrimSpace(v)
			switch {
			case reIDLike.MatchString(v):
				sigs[p].idLike++
			case reInt.MatchString(v):
				sigs[p].intLike++
				if n, err := strconv.Atoi(v); err == nil {
					sigs[p].values = append(sigs[p].values, n)
				}
			case reCJKOnly.MatchString(v):
				sigs[p].cjkLike++
			}
		}
	}
	guess := make([]string, c)
	usedIntPos := []int{}
	for p, s := range sigs {
		switch {
		case s.n > 0 && s.idLike*2 >= s.n:
			guess[p] = "编号"
		case s.n > 0 && s.cjkLike*2 >= s.n:
			guess[p] = "状态"
		case s.n > 0 && s.intLike*2 >= s.n:
			usedIntPos = append(usedIntPos, p)
		default:
			guess[p] = "列" + strconv.Itoa(p+1)
		}
	}
	// 两个整数列：中位数大者猜“库存”，小者猜“单价”；平局按位置先后。
	sort.Slice(usedIntPos, func(i, j int) bool {
		return median(sigs[usedIntPos[i]].values) > median(sigs[usedIntPos[j]].values)
	})
	if len(usedIntPos) >= 1 {
		guess[usedIntPos[0]] = "库存"
	}
	if len(usedIntPos) >= 2 {
		guess[usedIntPos[1]] = "单价"
	}
	for _, p := range usedIntPos[2:] {
		guess[p] = "数值" + strconv.Itoa(p+1)
	}
	return guess
}

func median(values []int) float64 {
	if len(values) == 0 {
		return -1
	}
	v := append([]int(nil), values...)
	sort.Ints(v)
	if len(v)%2 == 1 {
		return float64(v[len(v)/2])
	}
	return float64(v[len(v)/2-1]+v[len(v)/2]) / 2
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func trimAll(fields []string) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = strings.TrimSpace(f)
	}
	return out
}
