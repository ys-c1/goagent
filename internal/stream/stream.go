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

// JSONBuffer 是字符串/转义感知的增量 JSON 缓冲器。
// 逐块 Feed，只在最外层括号（depth 归零）闭合时吐出一个完整对象，
// 因此切点落在引号或转义中间不会产生非法前缀，解析次数等于对象数。
// 代价：单个对象只有在闭合括号到达后才能被解析并派发工具调用。
type JSONBuffer struct {
	b       strings.Builder
	inStr   bool
	escaped bool
	depth   int
	started bool
}

// NewJSONBuffer 建缓冲器。
func NewJSONBuffer() *JSONBuffer { return &JSONBuffer{} }

// Feed 吃进一个增量块，返回本次块内闭合的 0..n 个完整 JSON 对象。
// 不闭合的部分留在缓冲里等待后续块。
func (jb *JSONBuffer) Feed(chunk string) []string {
	var ready []string
	for i := 0; i < len(chunk); i++ {
		c := chunk[i]
		jb.b.WriteByte(c)
		if jb.inStr {
			switch {
			case jb.escaped:
				jb.escaped = false
			case c == '\\':
				jb.escaped = true
			case c == '"':
				jb.inStr = false
			}
			continue
		}
		switch c {
		case '"':
			jb.inStr = true
		case '{':
			jb.depth++
			jb.started = true
		case '}':
			jb.depth--
			if jb.started && jb.depth == 0 {
				ready = append(ready, jb.b.String())
				jb.b.Reset()
				jb.started = false
			}
		}
	}
	return ready
}

// Pending 返回尚未闭合的缓冲内容。
func (jb *JSONBuffer) Pending() string { return jb.b.String() }

// ParseReady 解析 Feed 吐出的完整对象，供工具编排直接消费。
func ParseReady(obj string) (map[string]any, error) {
	var out map[string]any
	if err := json.Unmarshal([]byte(obj), &out); err != nil {
		return nil, err
	}
	return out, nil
}
