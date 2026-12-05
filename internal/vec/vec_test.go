package vec

import (
	"math"
	"testing"
)

func TestTFIDFCosine(t *testing.T) {
	docs := []string{
		"白名单 配置 步骤 新增 发布",
		"白名单 配置 步骤 新增 发布", // 与第一条用词相同
		"限流 报错 排查 错误码 异常", // 主题完全不同
	}
	m := Fit(docs)
	v0, v1, v2 := m.Vec(docs[0]), m.Vec(docs[1]), m.Vec(docs[2])
	if got := Cosine(v0, v1); math.Abs(got-1.0) > 1e-9 {
		t.Fatalf("同文本归一化向量余弦应为 1，实为 %.4f", got)
	}
	if got := Cosine(v0, v2); got > 1e-9 {
		t.Fatalf("无共同 token 的余弦应为 0，实为 %.4f", got)
	}
}

func TestCrossTypeSimilarity(t *testing.T) {
	docs := []string{"a b c", "a b d", "x y z"}
	m := Fit(docs)
	texts := map[string]string{"k0": docs[0], "k1": docs[1], "k2": docs[2]}
	groups := map[string][]string{"g": {"k0", "k1", "k2"}}
	avg, pairs := CrossTypeSimilarity(m, texts, groups)
	if len(pairs) != 3 {
		t.Fatalf("3 个块应有 3 对，实为 %d", len(pairs))
	}
	if avg < 0 || avg > 1 {
		t.Fatalf("平均余弦越界 %.4f", avg)
	}
}
