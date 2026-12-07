// Package graph 做实体图谱的多跳遍历，带跳数限制与环保护。
package graph

import "goagent/internal/model"

// Edge 是一条有向边。
type Edge struct {
	From string
	To   string
	Rel  string
}

// Graph 是邻接表。
type Graph struct {
	adj map[string][]Edge
}

// New 建图。
func New() *Graph { return &Graph{adj: map[string][]Edge{}} }

// Add 加一条边，自环与空端点报错。
func (g *Graph) Add(e Edge) error {
	if e.From == "" || e.To == "" {
		return model.ErrBadOption
	}
	if e.From == e.To {
		return model.ErrBadOption
	}
	g.adj[e.From] = append(g.adj[e.From], e)
	return nil
}

// Walk 从 start 做广度遍历，返回按层序去重的节点，最多 maxHops 跳。
func (g *Graph) Walk(start string, maxHops int) []string {
	if maxHops <= 0 {
		return nil
	}
	seen := map[string]bool{start: true}
	out := []string{}
	frontier := []string{start}
	for hop := 0; hop < maxHops; hop++ {
		var next []string
		for _, cur := range frontier {
			for _, e := range g.adj[cur] {
				if seen[e.To] {
					continue
				}
				seen[e.To] = true
				out = append(out, e.To)
				next = append(next, e.To)
			}
		}
		if len(next) == 0 {
			break
		}
		frontier = next
	}
	return out
}

// PathExists 判断 maxHops 之内是否存在 from 到 to 的路径。
func (g *Graph) PathExists(from, to string, maxHops int) bool {
	for _, n := range g.Walk(from, maxHops) {
		if n == to {
			return true
		}
	}
	return false
}

// Degree 返回出入度之和，用于找热点实体。
func (g *Graph) Degree(node string) int {
	n := len(g.adj[node])
	for _, es := range g.adj {
		for _, e := range es {
			if e.To == node {
				n++
			}
		}
	}
	return n
}
