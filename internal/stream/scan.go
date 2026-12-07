package stream

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"

	"goagent/internal/model"
)

// ParseSSELine 解析单行 SSE。
//
// ok=false 表示该行不是可消费的数据帧（非 data: 行、载荷 JSON 非法或
// choices 为空）；[DONE] 帧返回 Final=true。返回的 Delta.Index 不赋值，
// 由调用方按可消费帧的先后顺序编号，语义与 ParseSSE 一致。
func ParseSSELine(line string) (model.Delta, bool) {
	ln := strings.TrimSpace(line)
	if !strings.HasPrefix(ln, "data:") {
		return model.Delta{}, false
	}
	payload := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
	if payload == "[DONE]" {
		return model.Delta{Final: true}, true
	}
	var obj struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(payload), &obj); err != nil {
		return model.Delta{}, false
	}
	if len(obj.Choices) == 0 {
		return model.Delta{}, false
	}
	return model.Delta{Text: obj.Choices[0].Delta.Content}, true
}

// ScanSSE 从 r 逐行扫描 SSE 流，每个可消费帧按序赋 Index 后回调 emit。
//
// 单行缓冲上限 1MiB，足以容纳带长上下文的 data 帧。扫描结束（含对端
// 中途断连导致的读错误）时返回 scanner 的错误；[DONE] 帧同样会被回调，
// 调用方应以 Delta.Final 作为正常终止判据——连接在 [DONE] 之前结束
// 属于流式中断，应由上层触发回滚。
func ScanSSE(r io.Reader, emit func(model.Delta)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	idx := 0
	for sc.Scan() {
		d, ok := ParseSSELine(sc.Text())
		if !ok {
			continue
		}
		d.Index = idx
		idx++
		emit(d)
	}
	return sc.Err()
}
