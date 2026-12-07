package graph

import "sort"

// NodeCount 返回图中出现过的不同节点数（边的两端都计入）。
func (g *Graph) NodeCount() int {
	seen := map[string]bool{}
	for from, es := range g.adj {
		seen[from] = true
		for _, e := range es {
			seen[e.To] = true
		}
	}
	return len(seen)
}

// EdgeCount 返回邻接表中存储的有向边条数（不去重）。
func (g *Graph) EdgeCount() int {
	n := 0
	for _, es := range g.adj {
		n += len(es)
	}
	return n
}

// Nodes 返回全部节点，字典序，便于稳定输出。
func (g *Graph) Nodes() []string {
	seen := map[string]bool{}
	for from, es := range g.adj {
		seen[from] = true
		for _, e := range es {
			seen[e.To] = true
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// HasEdge 判断是否存在 from -> to、关系为 rel 的直接边。
func (g *Graph) HasEdge(from, to, rel string) bool {
	for _, e := range g.adj[from] {
		if e.To == to && e.Rel == rel {
			return true
		}
	}
	return false
}

// Component 是一个弱连通分量（忽略边方向的并查集结果）。
type Component struct {
	ID    int
	Size  int
	Nodes []string
}

// WeakComponents 返回弱连通分量，按规模降序、节点名字典序稳定排列。
func (g *Graph) WeakComponents() []Component {
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		p, ok := parent[x]
		if !ok {
			parent[x] = x
			return x
		}
		if p != x {
			parent[x] = find(p)
		}
		return parent[x]
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	for from, es := range g.adj {
		find(from)
		for _, e := range es {
			find(e.To)
			union(from, e.To)
		}
	}
	groups := map[string][]string{}
	for n := range parent {
		root := find(n)
		groups[root] = append(groups[root], n)
	}
	var comps []Component
	for _, ns := range groups {
		sort.Strings(ns)
		comps = append(comps, Component{Size: len(ns), Nodes: ns})
	}
	sort.SliceStable(comps, func(i, j int) bool {
		if comps[i].Size != comps[j].Size {
			return comps[i].Size > comps[j].Size
		}
		return comps[i].Nodes[0] < comps[j].Nodes[0]
	})
	for i := range comps {
		comps[i].ID = i + 1
	}
	return comps
}

// ReachClosure 等价于 Walk 但返回完整可达集合（含起点），用于核对分裂副本
// 从规范入口出发能否走到彼此的下游。
func (g *Graph) ReachClosure(start string, maxHops int) []string {
	return append([]string{start}, g.Walk(start, maxHops)...)
}
