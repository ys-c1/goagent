package authz

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// ToolGrant 是某个角色对单个工具的授权：是否可调用 + 允许返回的列白名单。
// Fields 含 "*" 表示该工具不做行式字段裁剪（仅用于不触达租户数据的安全工具）。
type ToolGrant struct {
	Allow  bool     `json:"allow"`
	Fields []string `json:"fields"`
}

// RolePolicy 是一个角色的工具授权表。
type RolePolicy struct {
	DisplayName string               `json:"display_name"`
	Description string               `json:"description"`
	Tools       map[string]ToolGrant `json:"tools"`
}

// Policy 是按角色下发的完整授权策略。默认拒绝：角色或工具未声明即拒绝。
type Policy struct {
	Version int                   `json:"version"`
	Note    string                `json:"note"`
	Roles   map[string]RolePolicy `json:"roles"`
}

// LoadPolicyFile 从 JSON 策略文件加载（运营/客服/管理员的字段下发）。
func LoadPolicyFile(path string) (*Policy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取策略文件 %s: %w", path, err)
	}
	return ParsePolicy(raw)
}

// ParsePolicy 解析策略 JSON 并做基本校验。
func ParsePolicy(raw []byte) (*Policy, error) {
	var p Policy
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("解析策略 JSON: %w", err)
	}
	if len(p.Roles) == 0 {
		return nil, fmt.Errorf("策略中没有任何角色")
	}
	for role, rp := range p.Roles {
		for tool, g := range rp.Tools {
			if g.Allow && len(g.Fields) == 0 {
				return nil, fmt.Errorf("角色 %s 的工具 %s 允许调用但未声明字段白名单", role, tool)
			}
		}
	}
	return &p, nil
}

// Authorize 返回角色对工具的授权。ok=false 表示策略里没有这条授权（默认拒绝）；
// grant.Allow=false 表示显式拒绝（例如客服的 audit.list）。
func (p *Policy) Authorize(role, tool string) (ToolGrant, bool) {
	if p == nil {
		return ToolGrant{}, false
	}
	rp, ok := p.Roles[role]
	if !ok {
		return ToolGrant{}, false
	}
	g, ok := rp.Tools[tool]
	if !ok {
		return ToolGrant{}, false
	}
	return g, true
}

// CanCall 是工具调用边界用的快捷判定。
func (p *Policy) CanCall(role, tool string) bool {
	g, ok := p.Authorize(role, tool)
	return ok && g.Allow
}

// AllowedFields 返回角色对工具可见的列集合；"*" 时返回 nil 表示不裁剪。
// 第二个返回值 false 表示该工具未授权。
func (p *Policy) AllowedFields(role, tool string) ([]string, bool) {
	g, ok := p.Authorize(role, tool)
	if !ok || !g.Allow {
		return nil, false
	}
	for _, f := range g.Fields {
		if f == "*" {
			return nil, true // 不裁剪
		}
	}
	return append([]string(nil), g.Fields...), true
}

// RoleNames 返回策略中的角色名（排序，便于报告与测试）。
func (p *Policy) RoleNames() []string {
	out := make([]string, 0, len(p.Roles))
	for r := range p.Roles {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// ProjectRows 按字段白名单在服务端裁剪结果行。
//
//   - allowed 为 nil 且 unrestricted=true（Fields 含 "*"）时原样返回；
//   - 否则每行只保留 allowed 中的键，列顺序按 canonical 给出的规范顺序，
//     canonical 之外但在白名单里的键追加在末尾（保证不丢授权字段）；
//   - 输入行不会被修改；返回的是新切片与新 map。
//
// 返回实际保留的列名（规范顺序），供响应信封与审计使用。
func ProjectRows(rows []map[string]any, allowed []string, canonical []string) ([]map[string]any, []string) {
	if allowed == nil {
		// 调用方需自行区分 "*" 与“无授权”；这里按不裁剪处理仅用于安全工具。
		out := make([]map[string]any, len(rows))
		for i, r := range rows {
			cp := make(map[string]any, len(r))
			for k, v := range r {
				cp[k] = v
			}
			out[i] = cp
		}
		return out, nil
	}
	keep := map[string]bool{}
	for _, f := range allowed {
		keep[f] = true
	}
	ordered := make([]string, 0, len(allowed))
	seen := map[string]bool{}
	for _, c := range canonical {
		if keep[c] && !seen[c] {
			ordered = append(ordered, c)
			seen[c] = true
		}
	}
	for _, f := range allowed {
		if !seen[f] {
			ordered = append(ordered, f)
			seen[f] = true
		}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		cp := make(map[string]any, len(ordered))
		for _, f := range ordered {
			if v, ok := r[f]; ok {
				cp[f] = v
			}
		}
		out = append(out, cp)
	}
	return out, ordered
}

// ProjectRow 是单行版本。
func ProjectRow(row map[string]any, allowed []string, canonical []string) (map[string]any, []string) {
	rows, fields := ProjectRows([]map[string]any{row}, allowed, canonical)
	return rows[0], fields
}
