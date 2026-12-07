package recover

import (
	"context"
	"testing"
)

// TestHTTPProbeRealSSE 用真实 httptest + net/http 验证：
// 断连（hijack 强关、无 [DONE]）能被 ScanSSE/编排识别，回滚+锚点续传
// 后最终拼接与 MainAnswer 逐字节相等，且重试 TTFT 被真实测量到。
func TestHTTPProbeRealSSE(t *testing.T) {
	res, err := RunHTTPProbe(context.Background(), 24, 99)
	if err != nil {
		t.Fatalf("HTTP 探针失败：%v", err)
	}
	if res.Trials != 24 {
		t.Fatalf("trials=%d", res.Trials)
	}
	// 首次尝试必然强断 → AbortEvents 至少等于 trials（重试失败另计）。
	if res.AbortEvents < res.Trials {
		t.Fatalf("断连事件数 %d 应至少为 trial 数 %d", res.AbortEvents, res.Trials)
	}
	// p=0.3、两槽下绝大多数 trial 最终合并正确；留少量失败余量避免 flaky。
	if res.CorrectMerge < res.Trials-4 {
		t.Fatalf("逐字节合并成功 %d/%d，低于预期", res.CorrectMerge, res.Trials)
	}
	if res.TTFT.N != res.Trials {
		t.Fatalf("每个 trial 都应有首次重试 TTFT 样本，N=%d", res.TTFT.N)
	}
	if res.TTFT.Mean <= 0 || res.TTFT.P50 <= 0 {
		t.Fatalf("真实 TTFT 统计异常：%+v", res.TTFT)
	}
	// 服务器注入了 6ms 首帧延迟，p50 不应低于 3ms（否则测量口径有误），
	// 也不应超过 500ms（loopback 不该有调度级卡顿）。
	if res.TTFT.P50 < 3 || res.TTFT.P50 > 500 {
		t.Fatalf("实测重试 TTFT p50=%.2fms 超出合理区间", res.TTFT.P50)
	}
	if res.SuccessTheory != 0.91 {
		t.Fatalf("理论成功率应为 0.91，实得 %.2f", res.SuccessTheory)
	}
	t.Logf("HTTP 探针：合并 %d/%d，abort=%d，重试TTFT p50=%.2fms p95=%.2fms，经验成功率 %.2f",
		res.CorrectMerge, res.Trials, res.AbortEvents, res.TTFT.P50, res.TTFT.P95, res.SuccessEmpirical)
}
