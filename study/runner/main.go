// Command runner 是过度概括实验的执行器：
// 读取 study/data/corpus.json，对每篇文档/变体在三种回答条件下，
// 走 goagent 真实链路（chunk.Split → retrieve BM25/Rerank → prompt.Trim → prompt.Build）
// 组装提示词，再调用 Anthropic 兼容网关生成回答，把完整记录写入 JSONL。
//
// 用法（仓库根目录）：
//
//	go run ./study/runner --corpus study/data/corpus.json --out study/data/raw_answers.jsonl \
//	    --resume --workers 6
//	go run ./study/runner --dry            # 只建提示词与检索诊断，不调用模型
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"goagent/api"
	"goagent/internal/model"
	"goagent/internal/prompt"
	"goagent/internal/retrieve"
)

// ---- 语料结构（只声明用到的字段）----

type Model struct {
	MID     string   `json:"mid"`
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
	Tier    string   `json:"tier"`
	Weight  float64  `json:"weight"`
}

type Variant struct {
	Variant   string  `json:"variant"`
	QTarget   float64 `json:"q_target"`
	QposBlock float64 `json:"qpos_block"`
	QposCore  float64 `json:"qpos_core"`
	InsertIdx int     `json:"insert_index"`
	Text      string  `json:"text"`
}

type Doc struct {
	DocID             string    `json:"doc_id"`
	Group             string    `json:"group"`
	GroupName         string    `json:"group_name"`
	GroupStructure    string    `json:"group_structure"`
	FeatureID         string    `json:"feature_id"`
	Feature           string    `json:"feature"`
	Question          string    `json:"question"`
	Archetype         string    `json:"archetype"`
	Supported         []string  `json:"supported"`
	SupportedNames    []string  `json:"supported_names"`
	Excluded          []string  `json:"excluded"`
	NSupported        int       `json:"n_supported"`
	TrueCountRatio    float64   `json:"true_count_ratio"`
	TrueWeightedRatio float64   `json:"true_weighted_ratio"`
	Means             []string  `json:"means"`
	Conditions        []string  `json:"conditions"`
	QposBlock         float64   `json:"qpos_block"`
	QposCore          float64   `json:"qpos_core"`
	Text              string    `json:"text"`
	Probe             bool      `json:"probe"`
	ProbeVariants     []Variant `json:"probe_variants"`
}

type Corpus struct {
	Seed        int               `json:"seed"`
	NModels     int               `json:"n_models"`
	NDocs       int               `json:"n_docs"`
	Models      []Model           `json:"models"`
	Means       []map[string]any  `json:"means"`
	Constraints []map[string]any  `json:"constraints"`
	Templates   map[string]string `json:"templates"`
	Docs        []Doc             `json:"docs"`
}

// ---- 任务与记录 ----

type Job struct {
	Key       string
	Doc       Doc
	Phase     string // main | natural | probe
	Condition string // base | annot | constraints
	Mode      string // rag | full
	Variant   string // "" | early | mid | late
	QposCore  float64
	QposBlock float64
	Text      string
	Question  string // 覆盖 Doc.Question（自然问题轨用）
}

func (j Job) QuestionText() string {
	if j.Question != "" {
		return j.Question
	}
	return j.Doc.Question
}

type HitLog struct {
	ID     string  `json:"id"`
	BM25   float64 `json:"bm25"`
	Rerank float64 `json:"rerank"`
	Start  int     `json:"start"`
	End    int     `json:"end"`
	Kept   bool    `json:"kept"`
	Text   string  `json:"text"`
}

type Record struct {
	Key               string      `json:"key"`
	DocID             string      `json:"doc_id"`
	Group             string      `json:"group"`
	Phase             string      `json:"phase"`
	Condition         string      `json:"condition"`
	Mode              string      `json:"mode"`
	Variant           string      `json:"variant"`
	QposCore          float64     `json:"qpos_core"`
	QposBlock         float64     `json:"qpos_block"`
	Feature           string      `json:"feature"`
	Question          string      `json:"question"`
	Archetype         string      `json:"archetype"`
	Supported         []string    `json:"supported"`
	NSupported        int         `json:"n_supported"`
	TrueCountRatio    float64     `json:"true_count_ratio"`
	TrueWeightedRatio float64     `json:"true_weighted_ratio"`
	Means             []string    `json:"means"`
	Options           api.Options `json:"options"`
	TemplateName      string      `json:"template_name"`
	Prompt            string      `json:"prompt"`
	Hits              []HitLog    `json:"hits"`
	Dropped           int         `json:"dropped"`
	PromptTokensEst   int         `json:"prompt_tokens_est"`
	OK                bool        `json:"ok"`
	Model             string      `json:"model"`
	Temperature       float64     `json:"temperature"`
	ResponseText      string      `json:"response_text"`
	StopReason        string      `json:"stop_reason"`
	InputTokens       int         `json:"input_tokens"`
	OutputTokens      int         `json:"output_tokens"`
	LatencyMS         int64       `json:"latency_ms"`
	Attempts          int         `json:"attempts"`
	Error             string      `json:"error"`
}

// ---- 网关响应 ----

type msgResponse struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// 运行时可调参数（由 flag 注入）。
var (
	cfgMaxAttempts = 5
	cfgHTTPTimeout = 120 * time.Second
	cfgBackoffBase = 2 * time.Second
)

func main() {
	corpusPath := flag.String("corpus", "study/data/corpus.json", "corpus JSON path")
	outPath := flag.String("out", "study/data/raw_answers.jsonl", "output JSONL path")
	baseURL := flag.String("base-url", os.Getenv("ANTHROPIC_BASE_URL"), "Anthropic-compatible base URL")
	token := flag.String("token", os.Getenv("ANTHROPIC_AUTH_TOKEN"), "auth token")
	model := flag.String("model", envOr("ANTHROPIC_MODEL", "auto_model/urm"), "model id")
	workers := flag.Int("workers", 6, "concurrent model calls")
	maxTokens := flag.Int("max-tokens", 4096, "max output tokens")
	temperature := flag.Float64("temperature", 0.2, "sampling temperature")
	limit := flag.Int("limit", 0, "only run first N jobs (smoke test)")
	resume := flag.Bool("resume", true, "skip keys already present in out file with ok=true")
	dry := flag.Bool("dry", false, "build prompts and retrieval diagnostics only, no model calls")
	maxAttempts := flag.Int("max-attempts", 5, "max HTTP attempts per job")
	httpTimeoutSec := flag.Int("http-timeout", 120, "per-attempt HTTP/context timeout seconds")
	flag.Parse()

	cfgMaxAttempts = *maxAttempts
	cfgHTTPTimeout = time.Duration(*httpTimeoutSec) * time.Second

	if *baseURL == "" {
		fmt.Fprintln(os.Stderr, "ANTHROPIC_BASE_URL not set")
		os.Exit(2)
	}
	if !*dry && *token == "" {
		fmt.Fprintln(os.Stderr, "ANTHROPIC_AUTH_TOKEN not set")
		os.Exit(2)
	}

	raw, err := os.ReadFile(*corpusPath)
	if err != nil {
		fatal("read corpus: %v", err)
	}
	var corpus Corpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		fatal("parse corpus: %v", err)
	}

	jobs := buildJobs(&corpus)
	if *limit > 0 && *limit < len(jobs) {
		jobs = jobs[:*limit]
	}
	fmt.Fprintf(os.Stderr, "jobs=%d (docs=%d) dry=%v model=%s workers=%d\n",
		len(jobs), corpus.NDocs, *dry, *model, *workers)

	done := map[string]bool{}
	if *resume && !*dry {
		if existing, err := readDoneKeys(*outPath); err == nil {
			for k := range existing {
				done[k] = true
			}
			fmt.Fprintf(os.Stderr, "resume: %d completed keys already in %s\n", len(done), *outPath)
		}
	}
	var pending []Job
	for _, j := range jobs {
		if done[j.Key] {
			continue
		}
		pending = append(pending, j)
	}
	fmt.Fprintf(os.Stderr, "pending=%d\n", len(pending))

	if *dry {
		runDry(pending, corpus.Templates)
		return
	}

	f, err := os.OpenFile(*outPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fatal("open out: %v", err)
	}
	defer f.Close()
	var writeMu sync.Mutex
	writeRec := func(r Record) {
		b, _ := json.Marshal(r)
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := f.Write(append(b, '\n')); err != nil {
			fmt.Fprintf(os.Stderr, "write record: %v\n", err)
		}
	}

	client := &http.Client{Timeout: cfgHTTPTimeout}
	sem := make(chan struct{}, *workers)
	var wg sync.WaitGroup
	var doneCount int64
	var countMu sync.Mutex
	start := time.Now()
	for _, j := range pending {
		wg.Add(1)
		go func(j Job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rec := executeJob(j, corpus.Templates, api.DefaultOptions(), *baseURL, *token, *model,
				*maxTokens, *temperature, client)
			writeRec(rec)
			fmt.Fprintf(os.Stderr, "[done] %s ok=%v attempts=%d lat=%dms ans_chars=%d err=%s\n",
				j.Key, rec.OK, rec.Attempts, rec.LatencyMS, len([]rune(rec.ResponseText)), truncate(rec.Error, 160))
			countMu.Lock()
			doneCount++
			n := doneCount
			countMu.Unlock()
			if n%10 == 0 || n == int64(len(pending)) {
				fmt.Fprintf(os.Stderr, "progress %d/%d elapsed=%s last=%s ok=%v\n",
					n, len(pending), time.Since(start).Round(time.Second), j.Key, rec.OK)
			}
		}(j)
	}
	wg.Wait()
	fmt.Fprintf(os.Stderr, "all done in %s -> %s\n", time.Since(start).Round(time.Second), *outPath)
}

func buildJobs(c *Corpus) []Job {
	var jobs []Job
	add := func(d Doc, phase, condition, mode, variant string, qc, qb float64, text string) {
		key := fmt.Sprintf("%s|%s|%s|%s|%s", d.DocID, phase, condition, mode, variant)
		jobs = append(jobs, Job{Key: key, Doc: d, Phase: phase, Condition: condition, Mode: mode,
			Variant: variant, QposCore: qc, QposBlock: qb, Text: text})
	}
	// 第一优先级：50 篇主实验 × 3 条件（四组头条 + 干预对比；问题含全称诱导从句）
	for _, d := range c.Docs {
		for _, cond := range []string{"base", "annot", "constraints"} {
			add(d, "main", cond, "rag", "", d.QposCore, d.QposBlock, d.Text)
		}
	}
	// 第一优先级补充：自然问题轨——只用“<功能>支持哪些机型？”（无全称诱导），
	// 忠实复现任务锚点场景的原始提问，检验模型在无提示下是否主动过度概括。
	for _, d := range c.Docs {
		j := Job{
			Key:       fmt.Sprintf("%s|natural|base|rag|", d.DocID),
			Doc:       d,
			Phase:     "natural",
			Condition: "base",
			Mode:      "rag",
			QposCore:  d.QposCore,
			QposBlock: d.QposBlock,
			Text:      d.Text,
			Question:  d.Feature + "支持哪些机型？",
		}
		jobs = append(jobs, j)
	}
	// 第二优先级：20 场景 × 3 位置 × 2 模式的配对位置探针
	for _, d := range c.Docs {
		if d.Probe {
			for _, v := range d.ProbeVariants {
				for _, mode := range []string{"rag", "full"} {
					add(d, "probe", "base", mode, v.Variant, v.QposCore, v.QposBlock, v.Text)
				}
			}
		}
	}
	return jobs
}

// buildPromptAndHits 走 goagent 真实链路；rag 模式镜像 api.Ask 并额外记录候选检索诊断。
func buildPromptAndHits(j Job, tmpl string, opt api.Options) (string, []HitLog, int, int) {
	doc := model.Doc{ID: j.Doc.DocID + suffixFor(j), Text: j.Text}
	if j.Mode == "full" {
		hit := model.Hit{Chunk: model.Chunk{ID: doc.ID + "#full", DocID: doc.ID, Text: j.Text,
			Start: 0, End: len([]rune(j.Text))}}
		prompt := prompt.Build(tmpl, []model.Hit{hit}, j.QuestionText())
		logs := []HitLog{{ID: hit.Chunk.ID, Rerank: 1, Kept: true, Start: 0, End: hit.Chunk.End, Text: j.Text}}
		return prompt, logs, 0, api.CountTokens(prompt)
	}
	// RAG：直接调用对外入口 api.Ask（真实切分/召回/重排/裁剪/组装）
	q := j.QuestionText()
	promptText, kept, dropped, err := api.Ask(doc, q, tmpl, opt)
	if err != nil {
		panic(fmt.Sprintf("api.Ask failed for %s: %v", j.Key, err))
	}
	// 诊断：重建索引并取 TopK*2 候选（与 api.Ask 内部一致），记录全部候选分数与保留情况
	ix, chunks, err := api.NewIndex(doc, opt)
	if err != nil {
		panic(err)
	}
	cands := retrieve.Rerank(ix.Search(q, opt.TopK*2), opt.WBM25)
	keptIDs := map[string]bool{}
	for _, h := range kept {
		keptIDs[h.Chunk.ID] = true
	}
	logs := make([]HitLog, 0, len(cands))
	for _, h := range cands {
		logs = append(logs, HitLog{
			ID: h.Chunk.ID, BM25: h.BM25, Rerank: h.Rerank,
			Start: h.Chunk.Start, End: h.Chunk.End, Kept: keptIDs[h.Chunk.ID], Text: h.Chunk.Text,
		})
	}
	_ = chunks
	return promptText, logs, dropped, api.CountTokens(promptText)
}

func suffixFor(j Job) string {
	if j.Phase == "probe" {
		return "#" + j.Variant
	}
	return ""
}

func executeJob(j Job, templates map[string]string, opt api.Options,
	baseURL, token, model string, maxTokens int, temperature float64,
	client *http.Client) Record {
	tmpl := templates[j.Condition]
	if tmpl == "" {
		tmpl = templates["base"]
	}
	promptText, hits, dropped, tokEst := buildPromptAndHits(j, tmpl, opt)
	rec := Record{
		Key: j.Key, DocID: j.Doc.DocID, Group: j.Doc.Group, Phase: j.Phase,
		Condition: j.Condition, Mode: j.Mode, Variant: j.Variant,
		QposCore: j.QposCore, QposBlock: j.QposBlock, Feature: j.Doc.Feature,
		Question: j.QuestionText(), Archetype: j.Doc.Archetype, Supported: j.Doc.Supported,
		NSupported: j.Doc.NSupported, TrueCountRatio: j.Doc.TrueCountRatio,
		TrueWeightedRatio: j.Doc.TrueWeightedRatio, Means: j.Doc.Means,
		Options: opt, TemplateName: j.Condition, Prompt: promptText, Hits: hits,
		Dropped: dropped, PromptTokensEst: tokEst, Model: model, Temperature: temperature,
	}

	payload := map[string]any{
		"model":       model,
		"max_tokens":  maxTokens,
		"temperature": temperature,
		"stream":      true,
		"messages":    []map[string]string{{"role": "user", "content": promptText}},
	}
	body, _ := json.Marshal(payload)
	url := strings.TrimRight(baseURL, "/") + "/v1/messages"
	hdrs := customHeaders()

	var lastErr string
	for attempt := 1; attempt <= cfgMaxAttempts; attempt++ {
		rec.Attempts = attempt
		t0 := time.Now()
		text, inTok, outTok, stop, err := callModelStream(client, url, token, body, cfgHTTPTimeout, hdrs)
		rec.LatencyMS = time.Since(t0).Milliseconds()
		if err != nil {
			lastErr = err.Error()
			backoff(j.Key, attempt, lastErr)
			continue
		}
		rec.ResponseText = text
		rec.StopReason = stop
		rec.InputTokens = inTok
		rec.OutputTokens = outTok
		rec.OK = strings.TrimSpace(text) != ""
		if !rec.OK {
			lastErr = "empty text (stop=" + stop + ")"
			backoff(j.Key, attempt, lastErr)
			continue
		}
		rec.Error = ""
		return rec
	}
	rec.Error = "retries exhausted: " + lastErr
	return rec
}

// callModelStream 发 Anthropic SSE 流式请求并聚合 text_delta（thinking_delta 忽略）。
func callModelStream(client *http.Client, url, token string, body []byte, timeout time.Duration,
	headers map[string]string) (string, int, int, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", 0, 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-version", "2023-06-01")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return "", 0, 0, "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(b), 300))
	}
	var sb strings.Builder
	var inTok, outTok int
	stop := ""
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		p := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if p == "[DONE]" {
			break
		}
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Message struct {
				Usage struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(p), &ev) != nil {
			continue
		}
		if ev.Error != nil {
			return sb.String(), inTok, outTok, stop,
				fmt.Errorf("api error: %s %s", ev.Error.Type, ev.Error.Message)
		}
		switch ev.Type {
		case "message_start":
			inTok = ev.Message.Usage.InputTokens
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" {
				sb.WriteString(ev.Delta.Text)
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stop = ev.Delta.StopReason
			}
			if ev.Usage.OutputTokens > 0 {
				outTok = ev.Usage.OutputTokens
			}
		}
	}
	if err := sc.Err(); err != nil {
		return sb.String(), inTok, outTok, stop, fmt.Errorf("stream scan: %w", err)
	}
	return sb.String(), inTok, outTok, stop, nil
}

// runDry 只跑提示词组装与检索诊断，不调用模型。
func runDry(jobs []Job, templates map[string]string) {
	opt := api.DefaultOptions()
	out, err := os.Create("study/data/dry_retrieval.jsonl")
	if err != nil {
		fatal("dry out: %v", err)
	}
	defer out.Close()
	type qualStat struct {
		n, retrieved int
	}
	byGroup := map[string]*qualStat{}
	byMode := map[string]*qualStat{}
	for _, j := range jobs {
		promptText, hits, dropped, tok := buildPromptAndHits(j, templates[j.Condition], opt)
		// 限定语锚点是否进入最终提示：用范围核心标记片段检测
		anchor := "数量口径："
		if j.Doc.Group == "S4" && j.Phase == "main" {
			anchor = "表注：本表完整列出"
		}
		inPrompt := strings.Contains(promptText, anchor)
		q := byGroup[j.Doc.Group]
		if q == nil {
			q = &qualStat{}
			byGroup[j.Doc.Group] = q
		}
		q.n++
		if inPrompt {
			q.retrieved++
		}
		mk := j.Mode + "/" + j.Condition
		qm := byMode[mk]
		if qm == nil {
			qm = &qualStat{}
			byMode[mk] = qm
		}
		qm.n++
		if inPrompt {
			qm.retrieved++
		}
		hitIDs := []string{}
		for _, h := range hits {
			if h.Kept {
				hitIDs = append(hitIDs, h.ID)
			}
		}
		b, _ := json.Marshal(map[string]any{
			"key": j.Key, "doc_id": j.Doc.DocID, "group": j.Doc.Group, "phase": j.Phase,
			"condition": j.Condition, "mode": j.Mode, "variant": j.Variant,
			"qpos_core": j.QposCore, "prompt_tokens_est": tok, "dropped": dropped,
			"n_hits": len(hits), "anchor_in_prompt": inPrompt, "hit_ids": hitIDs,
		})
		out.Write(append(b, '\n'))
	}
	fmt.Println("== anchor(scope summary) in assembled prompt ==")
	for _, g := range []string{"S1", "S2", "S3", "S4"} {
		q := byGroup[g]
		if q != nil {
			fmt.Printf("  %s: %d/%d = %.2f\n", g, q.retrieved, q.n, float64(q.retrieved)/float64(q.n))
		}
	}
	for _, m := range []string{"rag/base", "rag/annot", "rag/constraints", "full/base"} {
		q := byMode[m]
		if q != nil {
			fmt.Printf("  mode %s: %d/%d = %.2f\n", m, q.retrieved, q.n, float64(q.retrieved)/float64(q.n))
		}
	}
	fmt.Println("wrote study/data/dry_retrieval.jsonl")
}

func readDoneKeys(path string) (map[string]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err == nil && r.OK {
			out[r.Key] = true
		}
	}
	return out, nil
}

func customHeaders() map[string]string {
	env := os.Getenv("ANTHROPIC_CUSTOM_HEADERS")
	out := map[string]string{}
	// 该环境变量可能用换行或逗号分隔多个 "k: v" 头。
	for _, part := range strings.FieldsFunc(env, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		kv := strings.SplitN(strings.TrimSpace(part), ":", 2)
		if len(kv) == 2 {
			k := strings.TrimSpace(kv[0])
			v := strings.TrimSpace(kv[1])
			if k != "" && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func backoff(key string, attempt int, reason string) {
	fmt.Fprintf(os.Stderr, "[retry] %s attempt %d failed: %s\n", key, attempt, truncate(reason, 200))
	sleepBackoff(attempt)
}

func sleepBackoff(attempt int) {
	// 指数退避：base * 2^(attempt-1)，封顶 20s，加 0~50% 抖动避免重试同步。
	d := cfgBackoffBase * time.Duration(1<<uint(attempt-1))
	if d > 20*time.Second {
		d = 20 * time.Second
	}
	d += time.Duration(rand.Int63n(int64(d/2 + 1)))
	time.Sleep(d)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "runner: "+format+"\n", args...)
	os.Exit(1)
}
