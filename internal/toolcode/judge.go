package toolcode

import (
	"errors"
	"fmt"

	"goagent/internal/model"
)

// CodeError 是携带数字返回码的工具错误。工具可以用它承载“非零但语义不同”
// 的返回——典型如 202 异步受理。骨架的 Orchestrate 会把它放进
// model.Result.Err；任何只判断 Err != nil 的编排/模型逻辑都会把它当成失败，
// 必须经 Catalog.JudgeResult 按 (tool, code) 做语义分流。
type CodeError struct {
	Tool    string
	Code    int
	Message string
}

func (e *CodeError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("tool %s return code %d: %s", e.Tool, e.Code, e.Message)
	}
	return fmt.Sprintf("tool %s return code %d", e.Tool, e.Code)
}

// AsCodeError 从 error 链中提取 *CodeError。
func AsCodeError(err error) (*CodeError, bool) {
	var ce *CodeError
	if errors.As(err, &ce) {
		return ce, true
	}
	return nil, false
}

// Verdict 是对一次 model.Result 的语义判定结果。
type Verdict struct {
	Tool    string
	Code    int
	HasCode bool
	Spec    Spec
	Class   Class
	Action  Action
}

// JudgeResult 按逐工具语义目录判定一次工具结果，把骨架的二元失败通道
// （Result.Err == nil / != nil）升级为语义分流：
//
//   - Err == nil：对应码 0（同步成功），查该工具的 ok 语义；
//   - Err 链含 *CodeError：按 (Result.Tool 或 CodeError.Tool, Code) 查目录，
//     202 会得到 ClassAccepted/ActionPoll 而非失败；
//   - 普通 error（无数字码）：目录无法解释，返回 ClassUnknown/ActionEscalate，
//     fail-closed，而不是被零/非零二分吞掉。
func (c *Catalog) JudgeResult(r model.Result) Verdict {
	v := Verdict{Tool: r.Tool}
	if r.Err == nil {
		spec, class, action := c.Classify(r.Tool, CodeOK)
		v.Code = CodeOK
		v.HasCode = true
		v.Spec = spec
		v.Class = class
		v.Action = action
		return v
	}
	if ce, ok := AsCodeError(r.Err); ok {
		tool := ce.Tool
		if tool == "" {
			tool = r.Tool
		}
		v.Tool = tool
		v.Code = ce.Code
		v.HasCode = true
		spec, class, action := c.Classify(tool, ce.Code)
		v.Spec = spec
		v.Class = class
		v.Action = action
		return v
	}
	v.Class = ClassUnknown
	v.Action = ActionEscalate
	return v
}
