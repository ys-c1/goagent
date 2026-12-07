// 依赖拓扑的加载期校验：版本固定、环检测、拓扑分层与并行度上界。
package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"sort"

	"goagent/internal/model"
)

// Plan 是一批工具调用编译出的执行计划。
type Plan struct {
	calls       []model.Call
	pred        map[string][]string // 直接前驱（仅保留本次调用涉及的工具）
	levels      [][]string          // Kahn 分层；有环时为部分结果
	width       int                 // 无依赖工具的最大独立集大小，即并行度上界
	cyclic      bool
	cycle       []string // 环上的节点
	warnings    []string
	fingerprint string // 拓扑+固定版本的哈希，工具升级若改动拓扑必变
}

// BuildPlan 把调用清单编译成计划，所有声明问题都在加载期暴露：
// 未知工具/未知依赖/版本漂移/依赖环。有环不报错而是告警，
// 编排器据此退回串行。
func (r *Registry) BuildPlan(calls []model.Call) (*Plan, error) {
	if len(calls) == 0 {
		return &Plan{calls: calls, width: 0}, nil
	}
	seen := map[string]bool{}
	nodes := make([]string, 0, len(calls))
	for _, c := range calls {
		if seen[c.Tool] {
			return nil, fmt.Errorf("%w: 同一工具在计划中重复 %s", model.ErrBadOption, c.Tool)
		}
		seen[c.Tool] = true
		if _, ok := r.tools[c.Tool]; !ok {
			return nil, fmt.Errorf("%w: 未注册工具 %s", model.ErrBadOption, c.Tool)
		}
		nodes = append(nodes, c.Tool)
	}

	pred := map[string][]string{}
	indeg := map[string]int{}
	edgeSet := map[string]bool{}
	for _, name := range nodes {
		indeg[name] = 0
	}
	// 依赖边：dep -> name。只保留本次调用实际包含的工具，
	// 但所有声明的依赖都必须存在且版本精确匹配。
	for _, name := range nodes {
		t := r.tools[name]
		for _, d := range t.Deps {
			if d.Name == "" || d.Name == name {
				return nil, fmt.Errorf("%w: 工具 %s 的依赖声明非法 %q", model.ErrBadOption, name, d.Name)
			}
			dep, ok := r.tools[d.Name]
			if !ok {
				return nil, fmt.Errorf("%w: 工具 %s 依赖未注册工具 %s", model.ErrBadOption, name, d.Name)
			}
			if d.Require == "" || dep.Version == "" {
				return nil, fmt.Errorf("%w: 依赖 %s->%s 未做版本固定", model.ErrBadOption, name, d.Name)
			}
			if dep.Version != d.Require {
				// 工具升级后不能悄悄改掉拓扑：精确版本对不上直接拒绝加载。
				return nil, fmt.Errorf("%w: 工具 %s 要求 %s==%s，实际为 %s",
					model.ErrBadOption, name, d.Name, d.Require, dep.Version)
			}
			key := d.Name + "->" + name
			if edgeSet[key] {
				continue
			}
			edgeSet[key] = true
			if !seen[d.Name] {
				// 被依赖的工具没进本次调用清单：依赖无从满足，属于声明错误。
				return nil, fmt.Errorf("%w: 工具 %s 的前置 %s 不在调用清单中", model.ErrBadOption, name, d.Name)
			}
			pred[name] = append(pred[name], d.Name)
			indeg[name]++
		}
		sort.Strings(pred[name])
	}

	// Kahn 拓扑排序并按可启动次序分层。
	remaining := map[string]int{}
	for n, d := range indeg {
		remaining[n] = d
	}
	frontier := make([]string, 0)
	for _, n := range nodes {
		if remaining[n] == 0 {
			frontier = append(frontier, n)
		}
	}
	sort.Strings(frontier)
	levels := make([][]string, 0)
	visited := map[string]bool{}
	for len(frontier) > 0 {
		sort.Strings(frontier)
		levels = append(levels, append([]string(nil), frontier...))
		var next []string
		for _, n := range frontier {
			visited[n] = true
			for _, m := range nodes {
				if remaining[m] > 0 && hasEdge(pred[m], n) {
					remaining[m]--
					if remaining[m] == 0 {
						next = append(next, m)
					}
				}
			}
		}
		frontier = next
	}

	p := &Plan{calls: calls, pred: pred, levels: levels}
	if len(visited) != len(nodes) {
		// 环上的节点永远拿不到零入度。
		var cyc []string
		for _, n := range nodes {
			if !visited[n] {
				cyc = append(cyc, n)
			}
		}
		sort.Strings(cyc)
		p.cyclic = true
		p.cycle = cyc
		p.width = 1 // 退回串行，并行度上界按 1 处理
		p.warnings = []string{
			fmt.Sprintf("工具依赖存在环 %v，加载期告警：本次执行退回串行", cyc),
		}
		slog.Warn("工具依赖环，退回串行执行", "cycle", cyc)
		return p, nil
	}
	p.width = antichainWidth(nodes, pred)
	p.fingerprint = fingerprint(nodes, r, pred)
	return p, nil
}

func hasEdge(edges []string, node string) bool {
	for _, e := range edges {
		if e == node {
			return true
		}
	}
	return false
}

// antichainWidth 求偏序集的最大反链大小。
// Dilworth 定理：有限偏序集中，最大反链元素数 = 最小链划分的链数；
// 对偏序的可比图构造二分图，最小链划分 = 顶点数 - 最大匹配（Kuhn 增广路）。
// 该值就是无依赖工具的最大独立集大小，即可达到的并行度上界。
func antichainWidth(nodes []string, pred map[string][]string) int {
	n := len(nodes)
	idx := map[string]int{}
	for i, n := range nodes {
		idx[n] = i
	}
	// reach[i][j]：i 是否先于 j（传递闭包，Floyd-Warshall）。
	reach := make([][]bool, n)
	for i := range reach {
		reach[i] = make([]bool, n)
	}
	for to, froms := range pred {
		for _, from := range froms {
			reach[idx[from]][idx[to]] = true
		}
	}
	for k := 0; k < n; k++ {
		for i := 0; i < n; i++ {
			if !reach[i][k] {
				continue
			}
			for j := 0; j < n; j++ {
				if reach[k][j] {
					reach[i][j] = true
				}
			}
		}
	}
	// 左部每个节点尝试在右部找增广路。
	matchR := make([]int, n)
	for i := range matchR {
		matchR[i] = -1
	}
	var augment func(l int, seen []bool) bool
	augment = func(l int, seen []bool) bool {
		for r := 0; r < n; r++ {
			if !reach[l][r] || seen[r] {
				continue
			}
			seen[r] = true
			if matchR[r] == -1 || augment(matchR[r], seen) {
				matchR[r] = l
				return true
			}
		}
		return false
	}
	matches := 0
	for l := 0; l < n; l++ {
		if augment(l, make([]bool, n)) {
			matches++
		}
	}
	return n - matches
}

// fingerprint 对“节点 + 精确版本 + 边集合”做规范化哈希。
// 固定下来的拓扑与声明版本任一变化都会改变指纹，可与锁文件比对，
// 防止工具升级悄悄改写拓扑。
func fingerprint(nodes []string, r *Registry, pred map[string][]string) string {
	sorted := append([]string(nil), nodes...)
	sort.Strings(sorted)
	h := sha256.New()
	for _, n := range sorted {
		fmt.Fprintf(h, "node %s@%s\n", n, r.tools[n].Version)
	}
	for _, n := range sorted {
		for _, p := range pred[n] {
			fmt.Fprintf(h, "edge %s@%s -> %s@%s\n",
				p, r.tools[p].Version, n, r.tools[n].Version)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// 以下访问器把 Plan 的只读信息暴露给编排器与调用方。

// Cyclic 报告依赖图是否含环。
func (p *Plan) Cyclic() bool { return p.cyclic }

// Cycle 返回环上未消化的节点（排序后）。
func (p *Plan) Cycle() []string { return append([]string(nil), p.cycle...) }

// Warnings 返回加载期告警，含环告警。
func (p *Plan) Warnings() []string { return append([]string(nil), p.warnings...) }

// Width 返回最大反链大小，即并行度上界。
func (p *Plan) Width() int { return p.width }

// ParallelismRange 返回并行度取值范围 [1, Width]；空计划下界为 0。
func (p *Plan) ParallelismRange() (lo, hi int) {
	if len(p.calls) == 0 {
		return 0, 0
	}
	return 1, p.width
}

// Fingerprint 返回拓扑+固定版本的哈希。
func (p *Plan) Fingerprint() string { return p.fingerprint }

// Levels 返回 Kahn 分层，仅供观测与测试使用。
func (p *Plan) Levels() [][]string {
	out := make([][]string, len(p.levels))
	for i, lv := range p.levels {
		out[i] = append([]string(nil), lv...)
	}
	return out
}
