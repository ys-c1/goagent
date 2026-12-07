package recover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"goagent/internal/model"
	"goagent/internal/stream"
)

// HTTPProbeResult 是真实 SSE 回环探针的结果。
type HTTPProbeResult struct {
	Trials           int       `json:"trials"`
	CorrectMerge     int       `json:"correctMerge"`
	TTFT             Stats     `json:"retryTtftMsStats"`
	TTFTSamplesMS    []float64 `json:"retryTtftSamplesMs,omitempty"`
	SuccessEmpirical float64   `json:"successEmpirical"`
	SuccessTheory    float64   `json:"successTheory"`
	FailP            float64   `json:"failP"`
	Slots            int       `json:"slots"`
	AbortEvents      int       `json:"abortEvents"`
	Note             string    `json:"note"`
}

const (
	probeFailP      = 0.30
	probeSlots      = 2
	probeTTFTSleep  = 6 * time.Millisecond // 模拟上游首 token 延迟
	probeChunkRunes = 4
)

// sseFrame 把一段文本编码成 OpenAI 风格的 SSE data 帧。
func sseFrame(text string) string {
	payload := fmt.Sprintf(`{"choices":[{"delta":{"content":%s}}]}`, mustJSONString(text))
	return "data: " + payload + "\n\n"
}

func mustJSONString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return strconv.Quote(s)
	}
	return string(b)
}

// fixedChunks 把 text 按每 n 个 rune 切成帧，返回每帧文本与全局字节区间。
func fixedChunks(text string, n int) []deltaChunk {
	var out []deltaChunk
	bytePos, runePos, total := 0, 0, utf8.RuneCountInString(text)
	for runePos < total {
		start := bytePos
		cur := 0
		for cur < n && bytePos < len(text) {
			_, sz := utf8.DecodeRuneInString(text[bytePos:])
			bytePos += sz
			cur++
		}
		out = append(out, deltaChunk{text: text[start:bytePos], gStart: start, gEnd: bytePos, runes: cur})
		runePos += cur
	}
	return out
}

// RunHTTPProbe 起一个进程内 SSE 服务器，用真实 net/http 客户端驱动
// Session 的“首断 → 回滚 → 锚点续传 →（可能再次失败）→ 成功”全过程，
// 测量重试首字墙钟延迟并核对最终拼接与 MainAnswer 逐字节相等。
//
// 服务器行为由查询参数脚本化：
//   - /stream?phase=first&cut=<byte>：输出到 cut 对应帧后 hijack 并直接
//     关闭 TCP 连接（真实断连，客户端读到读错误/EOF 且无 [DONE]）；
//   - /stream?phase=resume&resume=<byte>&fail=<0|1>：从 resume 偏移
//     续传 MainAnswer；fail=1 时输出约 40% 帧后同样强断，fail=0 时
//     完整输出并发送 [DONE]。
func RunHTTPProbe(ctx context.Context, trials int, seed int64) (*HTTPProbeResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if trials <= 0 {
		trials = 60
	}
	rng := rand.New(rand.NewSource(seed))

	mux := http.NewServeMux()
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("phase") {
		case "first":
			cut := atoiDefault(q.Get("cut"), len(MainAnswer))
			serveAbort(w, 0, cut)
		case "resume":
			resume := atoiDefault(q.Get("resume"), 0)
			if q.Get("fail") == "1" {
				sub := MainAnswer[resume:]
				chunks := fixedChunks(sub, probeChunkRunes)
				limit := len(chunks)*4/10 + 1
				abortAt := len(MainAnswer)
				if len(chunks) > 0 {
					idx := limit - 1
					if idx >= len(chunks) {
						idx = len(chunks) - 1
					}
					abortAt = resume + chunks[idx].gEnd
				}
				serveAbort(w, resume, abortAt)
			} else {
				serveComplete(w, resume)
			}
		default:
			http.Error(w, "bad phase", http.StatusBadRequest)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := &http.Client{Timeout: 30 * time.Second}

	res := &HTTPProbeResult{
		Trials: trials, FailP: probeFailP, Slots: probeSlots,
		SuccessTheory: 1 - powFloat(probeFailP, probeSlots),
		Note:          "墙钟为 loopback 实测；服务器在首帧前注入 6ms 上游 TTFT，帧间无睡眠。仿真模型 TTFT 含握手/prefill，量级另见 metrics JSON。",
	}
	ttfts := make([]float64, 0, trials)
	successN := 0
	allChunks := fixedChunks(MainAnswer, probeChunkRunes)

	for t := 0; t < trials; t++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sess := NewSession(ModeRollback, AnchorLastComplete)

		// 首次断连点：进度 0.2~0.9，对齐到固定帧边界。
		u := 0.2 + rng.Float64()*0.7
		j := cutChunkIndex(allChunks, u)
		cut := allChunks[j].gEnd
		_, done, err := fetchStream(ctx, client,
			srv.URL+"/stream?phase=first&cut="+strconv.Itoa(cut), sess, nil)
		if err != nil || !done {
			res.AbortEvents++
		}
		sess.Interrupt(fmt.Errorf("first upstream drop"))

		trialOK := false
		for r := 0; r < probeSlots; r++ {
			off := sess.BeginRetry()
			fail := rng.Float64() < probeFailP
			q := url.Values{}
			q.Set("phase", "resume")
			q.Set("resume", strconv.Itoa(off))
			if fail {
				q.Set("fail", "1")
			}
			var ttftMS float64
			_, done, err := fetchStream(ctx, client, srv.URL+"/stream?"+q.Encode(), sess, &ttftMS)
			if r == 0 {
				ttfts = append(ttfts, ttftMS)
			}
			if err != nil || !done || fail {
				res.AbortEvents++
				sess.Interrupt(fmt.Errorf("retry %d upstream drop", r+1))
				continue
			}
			sess.Complete()
			if sess.Shown() == MainAnswer {
				res.CorrectMerge++
				trialOK = true
			}
			break
		}
		if trialOK {
			successN++
		}
	}

	res.TTFT = Summarize(ttfts)
	res.TTFTSamplesMS = ttfts
	res.SuccessEmpirical = Rate(successN, trials)
	return res, nil
}

// serveAbort 以 hijack 方式写出响应头与 MainAnswer[base:cut] 的帧，
// 然后直接关闭 TCP 连接：客户端会读到连接中断且永远等不到 [DONE]。
func serveAbort(w http.ResponseWriter, base, cut int) {
	if cut < base {
		cut = base
	}
	if cut > len(MainAnswer) {
		cut = len(MainAnswer)
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nCache-Control: no-cache\r\nConnection: close\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}
	time.Sleep(probeTTFTSleep)
	for _, c := range fixedChunks(MainAnswer[base:cut], probeChunkRunes) {
		if _, err := fmt.Fprint(rw, sseFrame(c.text)); err != nil {
			return
		}
		if err := rw.Flush(); err != nil {
			return
		}
	}
	_ = rw.Flush()
	// 不显式写 chunked 终止 / [DONE]，defer 关闭连接即模拟上游断开。
}

// serveComplete 正常流式输出 MainAnswer[resume:] 并发送 [DONE]。
func serveComplete(w http.ResponseWriter, resume int) {
	if resume < 0 {
		resume = 0
	}
	if resume > len(MainAnswer) {
		resume = len(MainAnswer)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	time.Sleep(probeTTFTSleep)
	for _, c := range fixedChunks(MainAnswer[resume:], probeChunkRunes) {
		if _, err := fmt.Fprint(w, sseFrame(c.text)); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

// fetchStream 发起 SSE 请求并用 stream.ScanSSE 驱动 Session。
// ttftOut 非 nil 时记录首个内容帧的墙钟可见延迟（毫秒，含请求往返）。
func fetchStream(ctx context.Context, client *http.Client, rawURL string, sess *Session, ttftOut *float64) (frames int, done bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, false, err
	}
	t0 := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, false, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	first := true
	scanErr := stream.ScanSSE(resp.Body, func(d model.Delta) {
		if d.Final {
			done = true
			return
		}
		if first {
			if ttftOut != nil {
				*ttftOut = float64(time.Since(t0).Microseconds()) / 1000.0
			}
			first = false
		}
		frames++
		sess.Feed(d.Text)
	})
	return frames, done, scanErr
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func powFloat(p float64, n int) float64 {
	r := 1.0
	for i := 0; i < n; i++ {
		r *= p
	}
	return r
}
