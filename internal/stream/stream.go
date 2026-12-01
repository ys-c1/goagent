// Package stream 解析 SSE 行与结构化输出。
package stream

import (
	"encoding/json"
	"strings"

	"goagent/internal/model"
)

// ParseSSE 从 data: 行里取出增量片段，[DONE] 记为终止。
func ParseSSE(lines []string) []model.Delta {
	out := make([]model.Delta, 0, len(lines))
	idx := 0
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
		if payload == "[DONE]" {
			out = append(out, model.Delta{Index: idx, Final: true})
			idx++
			continue
		}
		var obj struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &obj); err != nil {
			continue
		}
		if len(obj.Choices) == 0 {
			continue
		}
		out = append(out, model.Delta{Index: idx, Text: obj.Choices[0].Delta.Content})
		idx++
	}
	return out
}

// Join 把增量拼成完整文本（跳过终止帧）。
func Join(ds []model.Delta) string {
	var b strings.Builder
	for _, d := range ds {
		if d.Final {
			continue
		}
		b.WriteString(d.Text)
	}
	return b.String()
}

// ExtractJSON 从可能带围栏的文本里取出第一个 JSON 对象。
func ExtractJSON(s string) (map[string]any, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	i := strings.Index(s, "{")
	j := strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return nil, model.ErrBudget
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(s[i:j+1]), &out); err != nil {
		return nil, err
	}
	return out, nil
}
