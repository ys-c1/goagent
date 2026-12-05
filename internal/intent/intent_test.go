package intent

import (
	"math/rand"
	"testing"
)

// TestFieldSetSize 验证核心约定：字段集合大小 == 可区分问题类型数。
func TestFieldSetSize(t *testing.T) {
	if Count != 4 {
		t.Fatalf("示例问题类型应为 4，实为 %d", Count)
	}
	for i := Intent(0); i < Count; i++ {
		f := Encode(i)
		// 每个意图编码后恰好激活一个字段。
		if f.Active() == "" {
			t.Fatalf("意图 %s 未激活任何字段", i)
		}
		back, err := f.Decode()
		if err != nil || back != i {
			t.Fatalf("字段集合往返失败：%s -> %v err=%v", i, back, err)
		}
	}
	// 显式核对四个字段名与四类一一对应。
	fields := map[string]bool{
		Encode(Def).Active(): true, Encode(Proc).Active(): true,
		Encode(Ts).Active(): true, Encode(Ref).Active(): true,
	}
	if len(fields) != Count {
		t.Fatalf("可区分字段数 %d != 类型数 %d", len(fields), Count)
	}
}

func TestRuleClassifier(t *testing.T) {
	cases := map[string]Intent{
		"什么是白名单":     Def,
		"怎么配置白名单":    Proc,
		"为什么白名单不生效":  Ts,
		"白名单的默认值是多少": Ref,
	}
	rule := Rule{}
	for q, want := range cases {
		if got := rule.Classify(q); got != want {
			t.Errorf("问题 %q 应分类为 %s，实为 %s", q, want, got)
		}
	}
}

// TestNoisyCascade 验证噪声分类器：误分率=0 时全对，=1 时全错。
func TestNoisyCascade(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	conf := map[Intent][]float64{
		Def: {0, 1, 0, 0}, Proc: {1, 0, 0, 0},
		Ts: {1, 0, 0, 0}, Ref: {1, 0, 0, 0},
	}
	perfect := Noisy{Gold: Proc, ErrRate: 0, Confusion: conf, Rand: rng}
	if perfect.Classify("x") != Proc {
		t.Fatal("误分率 0 必须返回金标准")
	}
	wrong := Noisy{Gold: Proc, ErrRate: 1, Confusion: conf, Rand: rng}
	if wrong.Classify("x") == Proc {
		t.Fatal("误分率 1 不应返回金标准")
	}
}
