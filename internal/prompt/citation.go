package prompt

import (
	"fmt"
	"sort"

	"goagent/internal/chunk"
	"goagent/internal/cite"
	"goagent/internal/model"
)

// Block 是带稳定 ID 的可裁剪上下文块。
// 旧的 Context 只有 Text/Priority，Ask 再靠 Text 反查 Hit（api.go 中按文本相等），
// 文本重复时会错配；引用核对必须以块 ID 为锚。
type Block struct {
	ID       string
	Text     string
	Priority int // 越大越先保留（与 Context.Priority 语义一致）
}

// Granularity 是引用统计与钉住规则的粒度。
type Granularity string

const (
	// GranBlock 块粒度：每个“被引用过的不同块”生成一条钉住规则。
	GranBlock Granularity = "block"
	// GranMarker 标记粒度：答案中每出现一次引用标记生成一条钉住规则。
	GranMarker Granularity = "marker"
)

// CitationRule 是规则集合中的一条引用保护规则。
// 规则数恰好等于所选粒度下的引用单元数：
// block 粒度 → len(DistinctBlocks(refs))；marker 粒度 → len(refs)。
type CitationRule struct {
	Seq      int    `json:"seq"`
	Gran     string `json:"granularity"`
	BlockID  string `json:"blockId"`
	Kind     string `json:"kind"` // 固定为 pin：引用钉住规则
	RefCount int    `json:"refCount"`
	Tokens   int    `json:"tokens"`
	Reason   string `json:"reason"`
}

// GuardResult 是引用感知裁剪的结果与规则轨迹。
type GuardResult struct {
	Kept        []Block        `json:"kept"`
	Dropped     []Block        `json:"dropped"`
	Rules       []CitationRule `json:"rules"`
	Refs        []cite.Ref     `json:"refs"`
	Dangling    []cite.Ref     `json:"dangling"`
	Budget      int            `json:"budget"`
	UsedTokens  int            `json:"usedTokens"`
	RuleCount   int            `json:"ruleCount"`
	Granularity string         `json:"granularity"`
}

// TrimCitationAware 执行“先统计引用，再用预算”的规则集合：
//
//	R0 统计：解析答案引用，按粒度计数（cite.Extract/Count）；
//	R1 校验：每个引用目标必须存在于 blocks，否则返回 cite.ErrUnknownBlock；
//	R2 立规：按粒度为每个引用单元生成一条 pin 规则，被引块进入钉住集；
//	R3 闸门：钉住块 token 之和超过 budget 时返回 model.ErrBudget——
//	        宁可报错要求扩预算/重写答案，也绝不静默丢弃被引块；
//	R4 填充：剩余预算按 Priority 降序贪心加入未钉住块（沿用 Trim 的贪心口径）；
//	R5 复核：对裁剪结果重跑 cite.Audit，悬空引用必须为 0，否则视为实现缺陷。
//
// 返回的 Rules 只含引用钉住规则，其条数 == 引用粒度单元数。
func TrimCitationAware(blocks []Block, budget int, refs []cite.Ref, gran Granularity) (*GuardResult, error) {
	if budget <= 0 {
		return nil, fmt.Errorf("%w: Budget=%d 需为正", model.ErrBadOption, budget)
	}
	byID := make(map[string]Block, len(blocks))
	for _, b := range blocks {
		if b.ID == "" {
			return nil, fmt.Errorf("%w: 存在空块 ID", model.ErrBadOption)
		}
		if _, dup := byID[b.ID]; dup {
			return nil, fmt.Errorf("%w: 块 ID 重复 %s", model.ErrBadOption, b.ID)
		}
		byID[b.ID] = b
	}

	// R1 引用目标校验。
	for _, r := range refs {
		if _, ok := byID[r.BlockID]; !ok {
			return nil, fmt.Errorf("%w: 标记 %s 指向不存在的块 %s", cite.ErrUnknownBlock, r.Raw, r.BlockID)
		}
	}

	counts := cite.Count(refs)
	distinct := cite.DistinctBlocks(refs)

	// R2 按粒度生成钉住规则；规则数 == 引用粒度单元数。
	rules := make([]CitationRule, 0)
	pinned := make(map[string]bool)
	switch gran {
	case GranBlock:
		for _, id := range distinct {
			b := byID[id]
			rules = append(rules, CitationRule{
				Seq:      len(rules) + 1,
				Gran:     string(GranBlock),
				BlockID:  id,
				Kind:     "pin",
				RefCount: counts[id],
				Tokens:   chunk.EstimateTokens(b.Text),
				Reason:   fmt.Sprintf("答案引用块 %s 共 %d 次，预算裁剪必须保留该块", id, counts[id]),
			})
			pinned[id] = true
		}
	case GranMarker:
		for _, r := range refs {
			b := byID[r.BlockID]
			rules = append(rules, CitationRule{
				Seq:      r.Order + 1,
				Gran:     string(GranMarker),
				BlockID:  r.BlockID,
				Kind:     "pin",
				RefCount: counts[r.BlockID],
				Tokens:   chunk.EstimateTokens(b.Text),
				Reason:   fmt.Sprintf("第 %d 个引用标记 %s 钉住块 %s", r.Order+1, r.Raw, r.BlockID),
			})
			pinned[r.BlockID] = true
		}
	default:
		return nil, fmt.Errorf("%w: 未知引用粒度 %q", model.ErrBadOption, gran)
	}

	// R3 预算闸门：钉住块的最小成本必须装得下。
	pinnedCost := 0
	for id := range pinned {
		pinnedCost += chunk.EstimateTokens(byID[id].Text)
	}
	if pinnedCost > budget {
		return nil, fmt.Errorf("%w: 被引块钉住需 %d token，超过预算 %d（引用规则 %d 条）；"+
			"应提高预算或改写答案，禁止丢弃已引用块", model.ErrBudget, pinnedCost, budget, len(rules))
	}

	// R4 先放钉住块，再用剩余预算按优先级贪心填充未钉住块。
	keptSet := make(map[string]bool, len(blocks))
	used := 0
	for id := range pinned {
		keptSet[id] = true
		used += chunk.EstimateTokens(byID[id].Text)
	}
	unpinned := make([]Block, 0, len(blocks)-len(pinned))
	for _, b := range blocks {
		if !pinned[b.ID] {
			unpinned = append(unpinned, b)
		}
	}
	sort.SliceStable(unpinned, func(i, j int) bool { return unpinned[i].Priority > unpinned[j].Priority })
	for _, b := range unpinned {
		n := chunk.EstimateTokens(b.Text)
		if used+n > budget {
			continue
		}
		used += n
		keptSet[b.ID] = true
	}

	// 按原始块顺序输出保留/丢弃，便于人工核对。
	kept := make([]Block, 0, len(keptSet))
	dropped := make([]Block, 0)
	for _, b := range blocks {
		if keptSet[b.ID] {
			kept = append(kept, b)
		} else {
			dropped = append(dropped, b)
		}
	}

	// R5 复核：零悬空是硬不变量。
	dangling := cite.Audit(refs, keptSet)
	if len(dangling) != 0 {
		return nil, fmt.Errorf("引用感知裁剪内部错误：仍有 %d 条悬空引用", len(dangling))
	}

	return &GuardResult{
		Kept:        kept,
		Dropped:     dropped,
		Rules:       rules,
		Refs:        refs,
		Dangling:    dangling,
		Budget:      budget,
		UsedTokens:  used,
		RuleCount:   len(rules),
		Granularity: string(gran),
	}, nil
}

// TrimPriorityIDs 是按 ID 键控的优先级裁剪（与 Trim 同语义，供实验对照）：
// Priority 降序稳定排序后按 EstimateTokens 贪心装入 budget。
func TrimPriorityIDs(blocks []Block, budget int) ([]Block, []Block) {
	cp := append([]Block(nil), blocks...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Priority > cp[j].Priority })
	keptSet := make(map[string]bool)
	used := 0
	for _, b := range cp {
		n := chunk.EstimateTokens(b.Text)
		if used+n > budget {
			continue
		}
		used += n
		keptSet[b.ID] = true
	}
	kept := make([]Block, 0, len(keptSet))
	dropped := make([]Block, 0)
	for _, b := range blocks {
		if keptSet[b.ID] {
			kept = append(kept, b)
		} else {
			dropped = append(dropped, b)
		}
	}
	return kept, dropped
}

// TrimRefCountIDs 按引用计数降序（计数相同按 Priority 降序、原顺序稳定）贪心裁剪。
// 这是“按引用计数丢”方案：计数越低越先丢，但它是软排序，不保证被引块必留。
func TrimRefCountIDs(blocks []Block, budget int, counts map[string]int) ([]Block, []Block) {
	cp := append([]Block(nil), blocks...)
	index := make(map[string]int, len(blocks))
	for i, b := range blocks {
		index[b.ID] = i
	}
	sort.SliceStable(cp, func(i, j int) bool {
		ci, cj := counts[cp[i].ID], counts[cp[j].ID]
		if ci != cj {
			return ci > cj
		}
		if cp[i].Priority != cp[j].Priority {
			return cp[i].Priority > cp[j].Priority
		}
		return index[cp[i].ID] < index[cp[j].ID]
	})
	return greedyByOrder(blocks, cp, budget)
}

// TrimWeightedIDs 按加权分 score = Priority + weight*RefCount 降序贪心裁剪，
// 代表“把引用计数当作优先级加分项”的折中方案（软保护，无钉住保证）。
func TrimWeightedIDs(blocks []Block, budget int, counts map[string]int, weight int) ([]Block, []Block) {
	cp := append([]Block(nil), blocks...)
	index := make(map[string]int, len(blocks))
	for i, b := range blocks {
		index[b.ID] = i
	}
	score := func(b Block) int { return b.Priority + weight*counts[b.ID] }
	sort.SliceStable(cp, func(i, j int) bool {
		si, sj := score(cp[i]), score(cp[j])
		if si != sj {
			return si > sj
		}
		return index[cp[i].ID] < index[cp[j].ID]
	})
	return greedyByOrder(blocks, cp, budget)
}

// greedyByOrder 按给定顺序贪心装预算，输出按原始块顺序归类的 kept/dropped。
func greedyByOrder(blocks, ordered []Block, budget int) ([]Block, []Block) {
	keptSet := make(map[string]bool)
	used := 0
	for _, b := range ordered {
		n := chunk.EstimateTokens(b.Text)
		if used+n > budget {
			continue
		}
		used += n
		keptSet[b.ID] = true
	}
	kept := make([]Block, 0, len(keptSet))
	dropped := make([]Block, 0)
	for _, b := range blocks {
		if keptSet[b.ID] {
			kept = append(kept, b)
		} else {
			dropped = append(dropped, b)
		}
	}
	return kept, dropped
}
