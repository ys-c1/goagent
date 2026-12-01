package main

import "strings"

// tcell 是带出处与事件标签的 rune 单元，用于在复刻旧替换管线时
// 精确记录“数据正文里的标记被哪一轮替换、落在最终输出的什么位置”。
type tcell struct {
	r    rune
	prov string // "template" 或 "data:<被注入的槽位键>"
	tag  int    // 由哪个替换事件写入；-1 表示模板原始 rune
}

// TEvent 记录一次 ReplaceAll 命中。
type TEvent struct {
	ID             int    `json:"id"`
	PassKey        string `json:"passKey"`
	Class          string `json:"class"` // template-slot | data-reexpansion
	DataSlot       string `json:"dataSlot,omitempty"`
	Marker         string `json:"marker"`
	PreStartRune   int    `json:"preStartRune"`
	PreEndRune     int    `json:"preEndRune"`
	Value          string `json:"value"`
	FinalStartRune int    `json:"finalStartRune"`
	FinalEndRune   int    `json:"finalEndRune"`
}

// TrackedRender 是带事件轨迹的旧语义渲染结果。
type TrackedRender struct {
	Output string
	Events []TEvent
}

// trackedLegacy 复刻 legacyFillOrdered 的逐轮 ReplaceAll，同时记录每次命中的
// 出处（模板槽位 vs 已注入数据中的标记）以及替换文本在最终串中的 rune 区间。
func trackedLegacy(tmpl string, vars map[string]string, order []string) TrackedRender {
	cells := make([]tcell, 0, len([]rune(tmpl)))
	for _, r := range tmpl {
		cells = append(cells, tcell{r: r, prov: "template", tag: -1})
	}

	var events []TEvent
	nextID := 0
	for _, key := range order {
		pat := []rune("{{" + key + "}}")

		// 先在当前串上按非重叠、从左到右找出全部命中（与 strings.ReplaceAll 一致）。
		var occ [][2]int
		for i := 0; i+len(pat) <= len(cells); {
			match := true
			for k := range pat {
				if cells[i+k].r != pat[k] {
					match = false
					break
				}
			}
			if match {
				occ = append(occ, [2]int{i, i + len(pat)})
				i += len(pat)
			} else {
				i++
			}
		}

		// 事件按从左到右记录。
		passStart := len(events)
		for _, oc := range occ {
			s, e := oc[0], oc[1]
			ev := TEvent{
				ID:           nextID,
				PassKey:      key,
				Marker:       string(pat),
				PreStartRune: s,
				PreEndRune:   e,
				Value:        vars[key],
				Class:        "template-slot",
			}
			if strings.HasPrefix(cells[s].prov, "data:") {
				ev.Class = "data-reexpansion"
				ev.DataSlot = strings.TrimPrefix(cells[s].prov, "data:")
			}
			events = append(events, ev)
			nextID++
		}

		// 从右向左重写，保证先前记录的左偏移仍然有效。
		passEvents := events[passStart:]
		for oi := len(occ) - 1; oi >= 0; oi-- {
			s, e := occ[oi][0], occ[oi][1]
			evID := passEvents[oi].ID
			val := []rune(vars[key])
			nc := make([]tcell, 0, len(cells)-(e-s)+len(val))
			nc = append(nc, cells[:s]...)
			for _, r := range val {
				nc = append(nc, tcell{r: r, prov: "data:" + key, tag: evID})
			}
			nc = append(nc, cells[e:]...)
			cells = nc
		}
	}

	var b strings.Builder
	for _, c := range cells {
		b.WriteRune(c.r)
	}
	out := b.String()

	// 由事件标签反查替换文本在最终输出中的 rune 区间。
	start := map[int]int{}
	end := map[int]int{}
	for idx, c := range cells {
		if c.tag < 0 {
			continue
		}
		if _, ok := start[c.tag]; !ok {
			start[c.tag] = idx
		}
		end[c.tag] = idx + 1
	}
	for i := range events {
		if s, ok := start[events[i].ID]; ok {
			events[i].FinalStartRune = s
			events[i].FinalEndRune = end[events[i].ID]
		}
	}
	return TrackedRender{Output: out, Events: events}
}
