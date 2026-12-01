// example.go 构造题目要求的六工具示例：两个写工具、四个读工具。
//
// 场景是订单与配额存储：
//   - W1 set_quota   写 quota        （设置租户配额）
//   - W2 pay_order   写 order        （订单置为已支付）
//   - R1 get_quota   读 quota        （配额查询，依赖 W1）
//   - R2 get_order   读 order        （订单查询，依赖 W2）
//   - R3 audit_both  读 quota,order  （对账，同时依赖 W1、W2）
//   - R4 get_usage   读 usage        （用量查询，不依赖任何写工具）
package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 示例工具名与资源键，供测试与压测复用。
const (
	W1SetQuota  = "set_quota"
	W2PayOrder  = "pay_order"
	R1GetQuota  = "get_quota"
	R2GetOrder  = "get_order"
	R3AuditBoth = "audit_both"
	R4GetUsage  = "get_usage"

	KQuota = Key("quota")
	KOrder = Key("order")
	KUsage = Key("usage")
)

// ExampleLatencies：写工具 20ms，读工具 10ms，便于核对串行段总耗时。
const (
	WriteLatency = 20 * time.Millisecond
	ReadLatency  = 10 * time.Millisecond
)

// NewExampleRegistry 注册六个示例工具。
func NewExampleRegistry() *Registry {
	r := NewRegistry()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(r.Register(Tool{
		Name: W1SetQuota, Access: Write, Writes: []Key{KQuota},
		Latency: WriteLatency,
		Work: func(s *Store, arg string) (string, error) {
			time.Sleep(WriteLatency)
			v, _ := strconv.Atoi(strings.TrimSpace(arg))
			s.Write(KQuota, v)
			return fmt.Sprintf("quota=%d", v), nil
		},
	}))
	must(r.Register(Tool{
		Name: W2PayOrder, Access: Write, Writes: []Key{KOrder},
		Latency: WriteLatency,
		Work: func(s *Store, arg string) (string, error) {
			time.Sleep(WriteLatency)
			v, _ := strconv.Atoi(strings.TrimSpace(arg))
			s.Write(KOrder, v)
			return fmt.Sprintf("order=%d(paid)", v), nil
		},
	}))
	must(r.Register(Tool{
		Name: R1GetQuota, Access: Read, Reads: []Key{KQuota},
		Latency: ReadLatency,
		Work: func(s *Store, _ string) (string, error) {
			time.Sleep(ReadLatency)
			v, ver := s.Read(KQuota)
			return fmt.Sprintf("quota=%d v%d", v, ver), nil
		},
	}))
	must(r.Register(Tool{
		Name: R2GetOrder, Access: Read, Reads: []Key{KOrder},
		Latency: ReadLatency,
		Work: func(s *Store, _ string) (string, error) {
			time.Sleep(ReadLatency)
			v, ver := s.Read(KOrder)
			return fmt.Sprintf("order=%d v%d", v, ver), nil
		},
	}))
	must(r.Register(Tool{
		Name: R3AuditBoth, Access: Read, Reads: []Key{KQuota, KOrder},
		Latency: ReadLatency,
		Work: func(s *Store, _ string) (string, error) {
			time.Sleep(ReadLatency)
			q, vq := s.Read(KQuota)
			o, vo := s.Read(KOrder)
			return fmt.Sprintf("audit quota=%d(v%d) order=%d(v%d)", q, vq, o, vo), nil
		},
	}))
	must(r.Register(Tool{
		Name: R4GetUsage, Access: Read, Reads: []Key{KUsage},
		Latency: ReadLatency,
		Work: func(s *Store, _ string) (string, error) {
			time.Sleep(ReadLatency)
			v, ver := s.Read(KUsage)
			return fmt.Sprintf("usage=%d v%d", v, ver), nil
		},
	}))
	return r
}

// ExampleCalls 是固定的演示调用序列：两写在前、四读在后。
func ExampleCalls() []Call {
	return []Call{
		{Tool: W1SetQuota, Arg: "100"},
		{Tool: W2PayOrder, Arg: "7"},
		{Tool: R1GetQuota},
		{Tool: R2GetOrder},
		{Tool: R3AuditBoth},
		{Tool: R4GetUsage},
	}
}

// NewExampleStore 预置 usage 键，模拟历史用量。
func NewExampleStore() *Store {
	s := NewStore()
	s.Write(KUsage, 42)
	return s
}
