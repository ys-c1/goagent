package recover

import (
	"math/rand"

	"goagent/internal/chunk"
)

// ResumeMode 描述重试时上游如何获得锚点之后的续写位置。
type ResumeMode int

const (
	// ResumeCheckpoint 服务端保留断点 / KV 缓存 / resume 游标：
	// prefill 不随锚点长度增长，TTFT 近似常量。
	ResumeCheckpoint ResumeMode = iota
	// ResumePrefix 普通 chat 接口：把锚点前缀作为 assistant 消息重放，
	// prefill 随锚点 token 数线性增长（无服务端 KV 复用时的真实代价）。
	ResumePrefix
)

// LatencyConfig 是确定性延迟模型参数（毫秒）。数值取自常见云端 SSE
// 链路的量级，仅用于受控仿真；真实墙钟由 httptest 探针另行实测。
type LatencyConfig struct {
	ConnectMeanMs   float64 // TCP+TLS+SSE 握手均值
	ConnectJitMs    float64 // 握手均匀抖动半幅
	QueueMs         float64 // 上游排队
	PrefillPerTok   float64 // 每 token prefill 毫秒
	FirstTokenMs    float64 // 首 token 解码/调度
	ChunkGapBaseMs  float64 // 每个增量帧的固定间隔
	ChunkGapPerRune float64 // 帧内每 rune 的生成间隔
}

// DefaultLatencyConfig 返回一组保守的中文流式链路参数。
func DefaultLatencyConfig() LatencyConfig {
	return LatencyConfig{
		ConnectMeanMs:   120,
		ConnectJitMs:    25,
		QueueMs:         45,
		PrefillPerTok:   1.1,
		FirstTokenMs:    25,
		ChunkGapBaseMs:  12,
		ChunkGapPerRune: 1.6,
	}
}

// LatencyModel 用固定种子的 rng 产生可复现的延迟样本。
type LatencyModel struct {
	cfg LatencyConfig
	rng *rand.Rand
}

// NewLatencyModel 构造延迟模型。
func NewLatencyModel(seed int64, cfg LatencyConfig) *LatencyModel {
	return &LatencyModel{cfg: cfg, rng: rand.New(rand.NewSource(seed))}
}

// TTFT 返回一次尝试从发起到第一个增量帧可见的模拟毫秒数。
//
// promptText 是 RAG 提示词（含上下文）；anchorText 是续传锚点前缀，
// 仅 ResumePrefix 模式计入 prefill。token 估算复用
// internal/chunk.EstimateTokens，与仓库其它部分同一口径。
func (m *LatencyModel) TTFT(promptText, anchorText string, mode ResumeMode) float64 {
	connect := m.cfg.ConnectMeanMs + (m.rng.Float64()*2-1)*m.cfg.ConnectJitMs
	prefill := float64(chunk.EstimateTokens(promptText)) * m.cfg.PrefillPerTok
	if mode == ResumePrefix {
		prefill += float64(chunk.EstimateTokens(anchorText)) * m.cfg.PrefillPerTok
	}
	return connect + m.cfg.QueueMs + prefill + m.cfg.FirstTokenMs
}

// ChunkGap 返回一个增量帧之后到下一帧的间隔毫秒（含 ±15% 抖动）。
func (m *LatencyModel) ChunkGap(chunkRunes int) float64 {
	jitter := 0.85 + m.rng.Float64()*0.3
	return (m.cfg.ChunkGapBaseMs + m.cfg.ChunkGapPerRune*float64(chunkRunes)) * jitter
}
