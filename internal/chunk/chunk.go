// Package chunk 按字符窗口切分文档，支持重叠与按句边界回退。
package chunk

import (
	"fmt"
	"strings"

	"goagent/internal/model"
)

// Split 把文档切成窗口大小 size、相邻重叠 overlap 的块。
// 窗口末端若不是句末（。！？\n），向前回退到最近的句末，但不短于 size/2。
func Split(d model.Doc, size, overlap int) ([]model.Chunk, error) {
	if size <= 0 || overlap < 0 || overlap >= size {
		return nil, fmt.Errorf("%w: size=%d overlap=%d", model.ErrBadOption, size, overlap)
	}
	r := []rune(d.Text)
	if len(r) == 0 {
		return nil, nil
	}
	var out []model.Chunk
	step := size - overlap
	for start := 0; start < len(r); start += step {
		end := start + size
		if end > len(r) {
			end = len(r)
		} else {
			cut := end
			for i := end - 1; i >= start+size/2; i-- {
				if strings.ContainsRune("。！？\n", r[i]) {
					cut = i + 1
					break
				}
			}
			end = cut
		}
		out = append(out, model.Chunk{
			ID:    fmt.Sprintf("%s#%d", d.ID, len(out)),
			DocID: d.ID,
			Text:  string(r[start:end]),
			Start: start,
			End:   end,
			No:    len(out) + 1,
		})
		if end == len(r) {
			break
		}
	}
	return out, nil
}

// EstimateTokens 用字符数粗估 token：中文按一字一 token，英文按四字符一 token。
func EstimateTokens(s string) int {
	cjk, other := 0, 0
	for _, r := range s {
		if r > 127 {
			cjk++
		} else {
			other++
		}
	}
	return cjk + (other+3)/4
}
