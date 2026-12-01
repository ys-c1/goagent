// Package scheduler 在工具注册表之上做读写标注、依赖推导与按并行度调度。
//
// 安检通道类比：同一行李被两个通道各查一次就是重复劳动；读读互不干扰可以并行，
// 而写后读（read-after-write）与写写若并行，读端拿到的是旧值，因此必须串行。
package scheduler

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"goagent/internal/model"
)

// ErrBadOption 表示工具或调度参数非法。
var ErrBadOption = errors.New("参数非法")

// Access 标注工具的读写属性。
type Access int

const (
	Read  Access = iota // 只读，不改变资源状态
	Write               // 写，会改变资源状态
)

// Key 是被访问资源（表/键/对象）的标识。
type Key string

// Tool 是带读写标注的工具。Work 接收共享 Store，由具体工具决定读写哪些键。
type Tool struct {
	Name    string
	Access  Access
	Reads   []Key // 读工具声明的依赖键
	Writes  []Key // 写工具声明的写入键（读工具留空）
	Latency time.Duration
	Work    func(store *Store, arg string) (string, error)
}

// Registry 存带标注的工具。
type Registry struct {
	tools map[string]Tool
	order []string
}

// NewRegistry 建注册表。
func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

// Register 注册工具，重名或空名报错。
func (r *Registry) Register(t Tool) error {
	if t.Name == "" || t.Work == nil {
		return fmt.Errorf("%w: 工具定义不完整", ErrBadOption)
	}
	if _, ok := r.tools[t.Name]; ok {
		return fmt.Errorf("%w: 工具重复 %s", ErrBadOption, t.Name)
	}
	r.tools[t.Name] = t
	r.order = append(r.order, t.Name)
	return nil
}

// Get 按名取工具。
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names 按注册顺序返回工具名。
func (r *Registry) Names() []string { return append([]string(nil), r.order...) }

// Pair 是一对必须串行的工具（无序对，按名字字典序归一）。
type Pair struct {
	A string
	B string
	// Kind: war = 写后读依赖（write-after-read 反方向的读端依赖），ww = 写写冲突
	Kind string
	// Key 是造成串行的资源键；写写对在多键冲突时取第一个。
	Key Key
}

func norm(a, b string) (string, string) {
	if a <= b {
		return a, b
	}
	return b, a
}

func hasKey(ks []Key, k Key) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}

// SerialPairs 反解“必须串行的工具对”集合。
//
// 规则（同一资源键上）：
//   - 读-读：无冲突，可并行；
//   - 写-读：读工具的 Reads 命中写工具写入的键时，构成写后读依赖，必须串行；
//   - 写-写：任意两个写工具必须串行（写写冲突，后写覆盖先写）。
func (r *Registry) SerialPairs() []Pair {
	var out []Pair
	seen := map[string]bool{}
	add := func(a, b, kind string, k Key) {
		x, y := norm(a, b)
		id := x + "|" + y
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, Pair{A: x, B: y, Kind: kind, Key: k})
	}
	var writes, reads []Tool
	for _, name := range r.order {
		t := r.tools[name]
		switch t.Access {
		case Write:
			writes = append(writes, t)
		case Read:
			reads = append(reads, t)
		}
	}
	// 写-写：写工具两两必须串行。
	for i := 0; i < len(writes); i++ {
		for j := i + 1; j < len(writes); j++ {
			add(writes[i].Name, writes[j].Name, "ww", "")
		}
	}
	// 写-读：读工具依赖的每个键若被某写工具写入，构成写后读串行边。
	for _, rd := range reads {
		for _, k := range rd.Reads {
			for _, wr := range writes {
				if hasKey(wr.Writes, k) {
					add(wr.Name, rd.Name, "war", k)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].A != out[j].A {
			return out[i].A < out[j].A
		}
		return out[i].B < out[j].B
	})
	return out
}

// WriteCount 返回写工具数，ReaderCount 返回读工具数。
func (r *Registry) WriteCount() int {
	n := 0
	for _, name := range r.order {
		if r.tools[name].Access == Write {
			n++
		}
	}
	return n
}

// ReaderCount 返回读工具数。
func (r *Registry) ReaderCount() int {
	n := 0
	for _, name := range r.order {
		if r.tools[name].Access == Read {
			n++
		}
	}
	return n
}

// WarCount 统计写后读串行边数：即每个写工具被多少个读工具依赖的求和，
// 也就是 Σ_w (#依赖 w 的读工具)。
func (r *Registry) WarCount() int {
	n := 0
	for _, p := range r.SerialPairs() {
		if p.Kind == "war" {
			n++
		}
	}
	return n
}

// StaleEvent 记录一次读到旧值。
type StaleEvent struct {
	Reader   string
	Key      Key
	Observed int // 读端实际看到的版本
	Expected int // 串行基准下应当看到的版本
	Diff     int // Expected - Observed
}

// Result 是一次调用的执行结果。
type Result struct {
	Tool   string
	Out    string
	Err    error
	Start  time.Duration // 相对整体起点的开始时刻
	Finish time.Duration
}

// Call 是一次工具调用，复用 model.Call。
type Call = model.Call

// Report 是一次调度运行的完整记录。
type Report struct {
	Mode        string // strict（依赖感知）或 naive（无视依赖的并行）
	Parallelism int    // 并行度上限 p
	Elapsed     time.Duration
	PeakWidth   int // 实测瞬时并发峰值
	Waves       int // 串行段（波次）数
	Results     []Result
	Stale       []StaleEvent
}

// Store 是带版本号的共享键值存储，也是读旧值的取证点。
type Store struct {
	mu       sync.Mutex
	values   map[Key]int
	versions map[Key]int
}

// NewStore 建空存储。
func NewStore() *Store {
	return &Store{values: map[Key]int{}, versions: map[Key]int{}}
}

// Write 写入并把该键版本加一。
func (s *Store) Write(k Key, v int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[k] = v
	s.versions[k]++
}

// Read 返回值与当前版本；键不存在时版本为 0。
func (s *Store) Read(k Key) (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[k], s.versions[k]
}

// Version 只看版本，供调度器做读旧值判定。
func (s *Store) Version(k Key) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versions[k]
}
