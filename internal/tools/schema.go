package tools

import (
	"fmt"

	"goagent/internal/model"
	"goagent/internal/param"
)

// ParamFn 是带结构化参数的工具实现：入参已经过 Schema 逐字段容错解析。
type ParamFn func(params map[string]any) (string, error)

// RegisterSchema 注册一个带字段级容错模式的工具。
//
// 这是对审稿意见“工具参数要能容错”的落地：调用到达时先用 Schema 解析
// c.Arg（通常是模型产出的 JSON 字符串），每个字段按自己的 Mode 决定
// 严格或宽松；任一字段在其模式下被拒，整次调用返回带逐字段原因的错误，
// 而不是让强类型反序列化抛出一个裸类型错误、使整条编排直接失败。
// 解析通过后才调用 fn，fn 拿到的是已归一化的强类型值。
func (r *Registry) RegisterSchema(name string, schema *param.Schema, confirm bool, fn ParamFn) error {
	if schema == nil || len(schema.Fields) == 0 {
		return fmt.Errorf("%w: schema 为空", model.ErrBadOption)
	}
	if schema.Tool == "" {
		schema.Tool = name
	}
	if fn == nil {
		return fmt.Errorf("%w: 工具函数为空", model.ErrBadOption)
	}
	t := Tool{
		Name:    name,
		Confirm: confirm,
		Fn: func(arg string) (string, error) {
			rep, err := schema.Parse(arg)
			if err != nil {
				return "", err
			}
			if !rep.OK() {
				return "", fmt.Errorf("%w: %s", model.ErrBadOption, rep.RejectSummary())
			}
			return fn(rep.Values)
		},
	}
	return r.Register(t)
}
