package eval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SealAlgorithm 是封存使用的哈希算法标识。
const SealAlgorithm = "sha256+canonical-json-v1"

// ManifestEntry 是单条参考答案的封存记录。
type ManifestEntry struct {
	SampleID   string `json:"sample_id"`
	SHA256     string `json:"sha256"`
	Provenance string `json:"provenance"`
	SealedAt   string `json:"sealed_at"`
}

// Manifest 是参考答案封存清单：先于任何评测运行生成，评测前必须校验通过。
type Manifest struct {
	Version        int             `json:"version"`
	Algorithm      string          `json:"algorithm"`
	Policy         string          `json:"policy"`
	SealedAt       string          `json:"sealed_at"`
	Seed           int64           `json:"seed"`
	SampleCount    int             `json:"sample_count"`
	Entries        []ManifestEntry `json:"entries"`
	ManifestSHA256 string          `json:"manifest_sha256"`
}

// referencePayload 是参与哈希的规范化载荷。Slots 按名排序，保证 map 编码确定性。
type referencePayload struct {
	SampleID  string        `json:"sample_id"`
	Reference string        `json:"reference"`
	Slots     []slotPayload `json:"slots"`
}

type slotPayload struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Scope string `json:"scope"`
}

// canonicalReferenceHash 计算单条参考答案的封存哈希。
func canonicalReferenceHash(s Sample) string {
	slots := make([]slotPayload, 0, len(s.Slots))
	for _, sl := range s.Slots {
		slots = append(slots, slotPayload{Name: sl.Name, Value: sl.Value, Scope: sl.Scope})
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Name < slots[j].Name })
	payload := referencePayload{SampleID: s.ID, Reference: s.Reference, Slots: slots}
	b, err := json.Marshal(payload)
	if err != nil {
		// 类型均为基础字符串，不会失败。
		panic(fmt.Sprintf("eval: 规范化参考答案失败: %v", err))
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ManifestHash 对“按样本序拼接的单条哈希”再做一次哈希，覆盖整份清单。
func ManifestHash(entries []ManifestEntry) string {
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e.SampleID))
		h.Write([]byte{0})
		h.Write([]byte(e.SHA256))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SealDataset 在任何模型运行之前封存全部参考答案，返回清单并回填 Sample.RefSHA256。
// 封存策略：只接受人工来源标记；模型生成的参考答案在这一步即被拒绝。
func SealDataset(samples []Sample, seed int64, sealedAt time.Time) (*Manifest, error) {
	if err := ValidateProvenance(samples); err != nil {
		return nil, err
	}
	ts := sealedAt.UTC().Format(time.RFC3339)
	entries := make([]ManifestEntry, 0, len(samples))
	for i := range samples {
		h := canonicalReferenceHash(samples[i])
		samples[i].RefSHA256 = h
		entries = append(entries, ManifestEntry{
			SampleID:   samples[i].ID,
			SHA256:     h,
			Provenance: samples[i].RefProvenance,
			SealedAt:   ts,
		})
	}
	m := &Manifest{
		Version:     1,
		Algorithm:   SealAlgorithm,
		Policy:      "参考答案必须在评测前由人工撰写/复核并封存；禁止使用受测模型或任何模型生成的参考答案。",
		SealedAt:    ts,
		Seed:        seed,
		SampleCount: len(samples),
		Entries:     entries,
	}
	m.ManifestSHA256 = ManifestHash(entries)
	return m, nil
}

// ValidateProvenance 是参考答案来源闸门：模型生成一律拒收。
func ValidateProvenance(samples []Sample) error {
	var bad []string
	for _, s := range samples {
		switch s.RefProvenance {
		case ProvenanceHumanSealed, ProvenanceHumanReviewed:
			if strings.TrimSpace(s.Reference) == "" {
				bad = append(bad, fmt.Sprintf("%s(空参考答案)", s.ID))
			}
		case ProvenanceModelGenerated:
			bad = append(bad, fmt.Sprintf("%s(模型生成参考答案，违反封存政策)", s.ID))
		default:
			bad = append(bad, fmt.Sprintf("%s(未知来源 %q)", s.ID, s.RefProvenance))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("eval: 参考答案来源校验失败，%d 条被入口拦截: %s", len(bad), strings.Join(bad, "; "))
	}
	return nil
}

// VerifyManifest 重新计算每条哈希与清单哈希，检测封存后任何篡改。
func VerifyManifest(samples []Sample, m *Manifest) error {
	if m == nil {
		return fmt.Errorf("eval: 缺少封存清单")
	}
	if len(m.Entries) != len(samples) {
		return fmt.Errorf("eval: 清单条数 %d 与样本数 %d 不一致", len(m.Entries), len(samples))
	}
	byID := make(map[string]ManifestEntry, len(m.Entries))
	for _, e := range m.Entries {
		byID[e.SampleID] = e
	}
	for _, s := range samples {
		e, ok := byID[s.ID]
		if !ok {
			return fmt.Errorf("eval: 样本 %s 不在封存清单中", s.ID)
		}
		got := canonicalReferenceHash(s)
		if got != e.SHA256 {
			return fmt.Errorf("eval: 样本 %s 参考答案哈希不匹配（封存后被改动或未按封存版本评测）", s.ID)
		}
		if s.RefProvenance != e.Provenance {
			return fmt.Errorf("eval: 样本 %s 来源标记与封存记录不一致", s.ID)
		}
	}
	if got := ManifestHash(m.Entries); got != m.ManifestSHA256 {
		return fmt.Errorf("eval: 清单整体哈希不匹配（manifest_sha256=%s 计算值=%s）", m.ManifestSHA256, got)
	}
	return nil
}

// WriteManifestJSON / ReadManifestJSON 供 CLI 落盘与复现。
func WriteManifestJSON(m *Manifest, path string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

func ReadManifestJSON(path string) (*Manifest, error) {
	b, err := readFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("eval: 解析封存清单 %s: %w", path, err)
	}
	return &m, nil
}
