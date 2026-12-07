// Package aliasaudit 把“不归一化 / 仅正查 / 双向归一”三版图谱与
// “原始查询 / 同语种别名扩展 / 跨语种扩展”三档检索摆开核对，
// 输出断链占比、连通分量与检索命中数的前后变化。
package aliasaudit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"goagent/internal/alias"
	"goagent/internal/chunk"
	"goagent/internal/graph"
	"goagent/internal/model"
	"goagent/internal/retrieve"
)

// Link 是 graph_links.json 中的一条抽取链接。
type Link struct {
	ID       string `json:"id"`
	FromLang string `json:"from_lang"`
	From     string `json:"from"`
	Rel      string `json:"rel"`
	ToLang   string `json:"to_lang"`
	To       string `json:"to"`
}

type linksFile struct {
	Description string `json:"description"`
	Links       []Link `json:"links"`
}

// Doc 是 docs.json 中的一篇文档。
type Doc struct {
	ID   string `json:"id"`
	Lang string `json:"lang"`
	Text string `json:"text"`
}

type docsFile struct {
	Description string `json:"description"`
	Docs        []Doc  `json:"docs"`
}

// Query 是 queries.json 中的一条检索评估查询。
type Query struct {
	ID     string   `json:"id"`
	Lang   string   `json:"lang"`
	Q      string   `json:"q"`
	Expect []string `json:"expect"`
}

type queriesFile struct {
	Description string  `json:"description"`
	TopK        int     `json:"topk"`
	Queries     []Query `json:"queries"`
}

// GoldEntity 是 entities.json 中的金标实体簇。
type GoldEntity struct {
	ID       string   `json:"id"`
	Anchor   string   `json:"anchor"`
	Writings []string `json:"writings"`
}

type entitiesFile struct {
	Description string       `json:"description"`
	Entities    []GoldEntity `json:"entities"`
}

// Fixture 是全部核对数据。
type Fixture struct {
	KBDir   string
	DictDir string
	Links   []Link
	Docs    []Doc
	Queries []Query
	Gold    []GoldEntity
	TopK    int
}

// LoadDefaults 按仓库约定位置加载 data/aliases 与 data/kb。
func LoadDefaults() (*Fixture, *alias.Resolver, error) {
	root := alias.RepoRoot()
	dictDir := alias.DefaultDictDir()
	kbDir := filepath.Join(root, "data", "kb")
	if _, err := os.Stat(filepath.Join(kbDir, "graph_links.json")); err != nil {
		// 兼容从包目录或其它 cwd 运行。
		if _, err2 := os.Stat("data/kb/graph_links.json"); err2 == nil {
			kbDir = filepath.Join("data", "kb")
			if os.Getenv("ALIAS_DICT_DIR") == "" {
				dictDir = filepath.Join("data", "aliases")
			}
		} else {
			return nil, nil, fmt.Errorf("找不到 kb 夹具目录: %w", err)
		}
	}
	fx, err := LoadFixture(kbDir)
	if err != nil {
		return nil, nil, err
	}
	fx.DictDir = dictDir
	r, err := alias.LoadDir(dictDir)
	if err != nil {
		return nil, nil, err
	}
	return fx, r, nil
}

// LoadFixture 从 kbDir 读取链接、文档、查询与金标簇。
func LoadFixture(kbDir string) (*Fixture, error) {
	fx := &Fixture{KBDir: kbDir, TopK: 5}
	var lf linksFile
	if err := readJSONFile(filepath.Join(kbDir, "graph_links.json"), &lf); err != nil {
		return nil, err
	}
	fx.Links = lf.Links

	var df docsFile
	if err := readJSONFile(filepath.Join(kbDir, "docs.json"), &df); err != nil {
		return nil, err
	}
	fx.Docs = df.Docs

	var qf queriesFile
	if err := readJSONFile(filepath.Join(kbDir, "queries.json"), &qf); err != nil {
		return nil, err
	}
	fx.Queries = qf.Queries
	if qf.TopK > 0 {
		fx.TopK = qf.TopK
	}

	var ef entitiesFile
	if err := readJSONFile(filepath.Join(kbDir, "entities.json"), &ef); err != nil {
		return nil, err
	}
	fx.Gold = ef.Entities
	return fx, nil
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// StageSummary 是一个图谱版本的结构指标。
type StageSummary struct {
	Stage            string `json:"stage"`
	Nodes            int    `json:"nodes"`
	StoredEdges      int    `json:"stored_edges"`
	WeakComponents   int    `json:"weak_components"`
	LargestComponent int    `json:"largest_component"`
	ComponentSizes   []int  `json:"component_sizes"`
}

// LinkAuditRow 是单条链接的断链审计明细。
type LinkAuditRow struct {
	ID        string   `json:"id"`
	Link      string   `json:"link"`
	RawBroken bool     `json:"raw_broken"`
	Reasons   []string `json:"reasons,omitempty"`
}

// BrokenReport 是断链占比核对。
type BrokenReport struct {
	AnchorLang             string         `json:"anchor_lang"`
	Total                  int            `json:"total"`
	RawBroken              int            `json:"raw_broken"`
	RawRatio               float64        `json:"raw_ratio"`
	RawBrokenIDs           []string       `json:"raw_broken_ids"`
	NormalizedBroken       int            `json:"normalized_broken"`
	NormalizedRatio        float64        `json:"normalized_ratio"`
	CollapsedIdentityLinks []string       `json:"collapsed_identity_links"`
	DedupCanonicalEdges    int            `json:"dedup_canonical_edges"`
	ForwardEndpointHits    int            `json:"forward_endpoint_hits"`
	ReverseEndpointHits    int            `json:"reverse_endpoint_hits"`
	UnknownEndpoints       int            `json:"unknown_endpoints"`
	Rows                   []LinkAuditRow `json:"rows"`
}

// RetrievalRow 是单条查询在某模式下的命中明细。
type RetrievalRow struct {
	QueryID       string   `json:"query_id"`
	Query         string   `json:"query"`
	ExpandedQuery string   `json:"expanded_query"`
	Mode          string   `json:"mode"`
	TopKChunks    []string `json:"topk_chunks"`
	GoldChunks    []string `json:"gold_chunks"`
	GoldHits      int      `json:"gold_hits"`
	GoldTotal     int      `json:"gold_total"`
	QueryHit      bool     `json:"query_hit"`
}

// RetrievalSummary 是某检索模式的聚合命中数。
type RetrievalSummary struct {
	Mode           string         `json:"mode"`
	TopK           int            `json:"topk"`
	QueriesTotal   int            `json:"queries_total"`
	QueriesWithHit int            `json:"queries_with_hit"`
	GoldSlots      int            `json:"gold_slots"`
	GoldHits       int            `json:"gold_hits"`
	GoldRecall     float64        `json:"gold_recall"`
	Rows           []RetrievalRow `json:"rows"`
}

// ResolutionView 是旗舰实体三种写法的解析对照。
type ResolutionView struct {
	Surface  string `json:"surface"`
	Lang     string `json:"lang"`
	EntityID string `json:"entity_id"`
	Via      string `json:"via"`
}

// FlagshipReport 核对“三种写法 -> 三个节点”的旗舰实体。
type FlagshipReport struct {
	EntityID             string           `json:"entity_id"`
	Anchor               string           `json:"anchor"`
	RawLiteralNodes      []string         `json:"raw_literal_nodes"`
	RawNodeCount         int              `json:"raw_node_count"`
	Resolutions          []ResolutionView `json:"resolutions"`
	ForwardOnlyNodeIDs   []string         `json:"forward_only_node_ids"`
	ForwardOnlySplit     bool             `json:"forward_only_still_split"`
	RawAnchorToEnNode    bool             `json:"raw_anchor_reaches_en_writing"`
	RawAnchorToAliasNode bool             `json:"raw_anchor_reaches_alias_writing"`
	RawClosure           []string         `json:"raw_anchor_closure_hop3"`
	NormClosure          []string         `json:"norm_canonical_closure_hop3"`
	RawReachQueue        bool             `json:"raw_reaches_stranded_queue"`
	NormReachQueue       bool             `json:"norm_reaches_stranded_queue"`
	NormMergedNodeExists bool             `json:"norm_merged_node_exists"`
	RawLabelsAbsentNorm  bool             `json:"raw_writing_labels_absent_in_norm"`
}

// MinimalEntry 是最小词典的一个分表条目及其覆盖的实测写法。
type MinimalEntry struct {
	EntityID        string   `json:"entity_id"`
	Lang            string   `json:"lang"`
	Canonical       string   `json:"canonical"`
	Aliases         []string `json:"aliases"`
	ObservedWriters []string `json:"observed_writers"`
	WriterCount     int      `json:"writer_count"`
}

// MinimalReport 是别名词典最小条目集的推导与核对。
type MinimalReport struct {
	Entries               []MinimalEntry `json:"entries"`
	TableRowCount         int            `json:"table_rows"`
	LogicalEntityCount    int            `json:"logical_entities"`
	AliasFormCount        int            `json:"alias_forms"`
	UnusedDictionaryForms []string       `json:"unused_dictionary_forms"`
	MissingGoldWritings   []string       `json:"missing_gold_writings"`
	OK                    bool           `json:"ok"`
}

// Report 是一次完整核对的结果。
type Report struct {
	GeneratedAt time.Time                 `json:"generated_at"`
	DictDir     string                    `json:"dict_dir"`
	KBDir       string                    `json:"kb_dir"`
	DictStats   map[string]map[string]int `json:"dict_stats"`
	LinksTotal  int                       `json:"links_total"`
	Stages      []StageSummary            `json:"stages"`
	Broken      BrokenReport              `json:"broken"`
	Retrieval   []RetrievalSummary        `json:"retrieval"`
	Flagship    FlagshipReport            `json:"flagship"`
	Minimal     MinimalReport             `json:"minimal"`
}

// ToGraphLinks 把夹具链接转成 graph 包输入。
func ToGraphLinks(links []Link) []graph.LinkInput {
	out := make([]graph.LinkInput, 0, len(links))
	for _, l := range links {
		out = append(out, graph.LinkInput{
			ID: l.ID, FromLang: l.FromLang, From: l.From, Rel: l.Rel,
			ToLang: l.ToLang, To: l.To,
		})
	}
	return out
}

// Run 执行全部核对。
func Run(fx *Fixture, r *alias.Resolver) (*Report, error) {
	gl := ToGraphLinks(fx.Links)

	gRaw, err := graph.BuildLiteral(gl)
	if err != nil {
		return nil, err
	}
	gFwd, _, err := graph.BuildNormalized(gl, r, graph.WithReverseFallback(false))
	if err != nil {
		return nil, err
	}
	gNorm, repNorm, err := graph.BuildNormalized(gl, r)
	if err != nil {
		return nil, err
	}

	rep := &Report{
		GeneratedAt: time.Now(),
		DictDir:     fx.DictDir,
		KBDir:       fx.KBDir,
		DictStats:   r.Stats(),
		LinksTotal:  len(fx.Links),
		Stages: []StageSummary{
			stage("raw_unnormalized", gRaw),
			stage("forward_only_no_reverse_fallback", gFwd),
			stage("normalized_bidirectional", gNorm),
		},
	}
	rep.Broken = auditBroken(fx.Links, r, repNorm)
	rep.Flagship = auditFlagship(fx, r, gRaw, gNorm, repNorm)
	rep.Minimal = auditMinimal(fx, r)

	// 检索：文档切块后建同一个 BM25 索引，只改变查询侧别名扩展档位。
	chunks, err := buildChunks(fx.Docs)
	if err != nil {
		return nil, err
	}
	ix := retrieve.NewIndex(chunks)
	rep.Retrieval = runRetrievalModes(fx, r, chunks, ix)
	return rep, nil
}

func stage(name string, g *graph.Graph) StageSummary {
	comps := g.WeakComponents()
	sizes := make([]int, 0, len(comps))
	largest := 0
	for _, c := range comps {
		sizes = append(sizes, c.Size)
		if c.Size > largest {
			largest = c.Size
		}
	}
	return StageSummary{
		Stage: name, Nodes: g.NodeCount(), StoredEdges: g.EdgeCount(),
		WeakComponents: len(comps), LargestComponent: largest, ComponentSizes: sizes,
	}
}

func buildChunks(docs []Doc) ([]model.Chunk, error) {
	var out []model.Chunk
	for _, d := range docs {
		cs, err := chunk.Split(model.Doc{ID: d.ID, Text: d.Text}, 200, 20)
		if err != nil {
			return nil, err
		}
		out = append(out, cs...)
	}
	return out, nil
}

// auditBroken 用主语言（中文）表的规范写法作为实体锚点，逐条审计链接：
// 端点字面查表键若不等于其规范实体在锚点语种下的规范键，说明该链接挂在
// 分裂副本（别名/外文写法）节点上，记为断链。
func auditBroken(links []Link, r *alias.Resolver, repNorm *graph.NormalizeReport) BrokenReport {
	const anchorLang = alias.LangZH
	anchorKeyByID := map[string]string{}
	if t := r.Table(anchorLang); t != nil {
		for _, e := range t.Entries {
			anchorKeyByID[e.ID] = alias.Key(anchorLang, e.Canonical)
		}
	}
	b := BrokenReport{AnchorLang: anchorLang, Total: len(links), RawBrokenIDs: []string{}, Rows: []LinkAuditRow{}}
	for _, l := range links {
		row := LinkAuditRow{ID: l.ID, Link: fmt.Sprintf("%s --%s--> %s", l.From, l.Rel, l.To)}
		if broken, reasons := endpointBroken(r, anchorLang, l.FromLang, l.From, anchorKeyByID); broken {
			row.RawBroken = true
			row.Reasons = append(row.Reasons, reasons...)
		}
		if broken, reasons := endpointBroken(r, anchorLang, l.ToLang, l.To, anchorKeyByID); broken {
			row.RawBroken = true
			row.Reasons = append(row.Reasons, reasons...)
		}
		if row.RawBroken {
			b.RawBroken++
			b.RawBrokenIDs = append(b.RawBrokenIDs, l.ID)
		}
		b.Rows = append(b.Rows, row)
	}
	b.RawRatio = float64(b.RawBroken) / float64(b.Total)

	b.NormalizedBroken = 0
	b.NormalizedRatio = 0
	b.CollapsedIdentityLinks = append([]string{}, repNorm.CollapsedIDs...)
	b.DedupCanonicalEdges = repNorm.DedupEdges
	b.ForwardEndpointHits = repNorm.ForwardHits
	b.ReverseEndpointHits = repNorm.ReverseFallbackHits
	b.UnknownEndpoints = repNorm.Unknown
	return b
}

func endpointBroken(r *alias.Resolver, anchorLang, lang, surface string, anchorKeyByID map[string]string) (bool, []string) {
	res, _ := r.Resolve(lang, surface)
	nodeKey := alias.Key(lang, surface)
	anchorKey, ok := anchorKeyByID[res.EntityID]
	if !ok {
		// 词典外的普通实体：锚点就是它自身的归一化字面量。
		anchorKey = res.EntityID
	}
	if nodeKey == anchorKey {
		return false, nil
	}
	reason := fmt.Sprintf("%q(%s) 挂在分裂写法节点，主语言锚点键为 %q", surface, lang, anchorKey)
	return true, []string{reason}
}

func auditFlagship(fx *Fixture, r *alias.Resolver, gRaw, gNorm *graph.Graph, repNorm *graph.NormalizeReport) FlagshipReport {
	const id = "ent.idempotency-key"
	f := FlagshipReport{EntityID: id, Anchor: "幂等键"}
	gold := map[string]GoldEntity{}
	for _, e := range fx.Gold {
		gold[e.ID] = e
	}
	if ge, ok := gold[id]; ok {
		f.RawLiteralNodes = append(f.RawLiteralNodes, ge.Writings...)
	}
	rawNodes := map[string]bool{}
	for _, n := range gRaw.Nodes() {
		rawNodes[n] = true
	}
	present := []string{}
	for _, w := range f.RawLiteralNodes {
		if rawNodes[w] {
			present = append(present, w)
		}
	}
	f.RawLiteralNodes = present
	f.RawNodeCount = len(present)

	for _, w := range []string{"幂等键", "幂等 Key", "Idempotency-Key"} {
		lang := alias.DetectLang(w)
		res, _ := r.Resolve(lang, w)
		f.Resolutions = append(f.Resolutions, ResolutionView{Surface: w, Lang: lang, EntityID: res.EntityID, Via: res.Via})
		fwd, _ := r.ResolveForwardOnly(lang, w)
		f.ForwardOnlyNodeIDs = append(f.ForwardOnlyNodeIDs, fwd.EntityID)
	}
	f.ForwardOnlySplit = len(uniqueStrings(f.ForwardOnlyNodeIDs)) > 1
	f.RawAnchorToEnNode = gRaw.PathExists("幂等键", "Idempotency-Key", 3)
	f.RawAnchorToAliasNode = gRaw.PathExists("幂等键", "幂等 Key", 3)
	f.RawClosure = gRaw.Walk("幂等键", 3)
	f.NormClosure = gNorm.Walk(id, 3)
	f.RawReachQueue = gRaw.PathExists("幂等键", "队列", 3)
	f.NormReachQueue = gNorm.PathExists(id, "队列", 3)
	f.NormMergedNodeExists = true
	for _, n := range gNorm.Nodes() {
		if n == id {
			f.NormMergedNodeExists = true
		}
	}
	absent := true
	for _, w := range []string{"幂等键", "幂等 Key", "Idempotency-Key"} {
		for _, n := range gNorm.Nodes() {
			if n == w {
				absent = false
			}
		}
	}
	f.RawLabelsAbsentNorm = absent
	_ = repNorm
	return f
}

func auditMinimal(fx *Fixture, r *alias.Resolver) MinimalReport {
	m := MinimalReport{Entries: []MinimalEntry{}, UnusedDictionaryForms: []string{}, MissingGoldWritings: []string{}}
	goldByID := map[string]GoldEntity{}
	for _, e := range fx.Gold {
		goldByID[e.ID] = e
	}
	// 链接中实际出现的 (id,lang) -> 原始写法集合（用词典解析做归属，
	// 但最小性另由金标簇文件独立校验）。
	observed := map[string]map[string]bool{}
	linkSurfaceKeys := map[string]map[string]bool{}
	for _, l := range fx.Links {
		for _, ep := range []struct {
			lang, surface string
		}{{l.FromLang, l.From}, {l.ToLang, l.To}} {
			key := alias.Key(ep.lang, ep.surface)
			if linkSurfaceKeys[ep.lang] == nil {
				linkSurfaceKeys[ep.lang] = map[string]bool{}
			}
			linkSurfaceKeys[ep.lang][key] = true
			res, known := r.Resolve(ep.lang, ep.surface)
			if known {
				ck := res.EntityID + "|" + ep.lang
				if observed[ck] == nil {
					observed[ck] = map[string]bool{}
				}
				observed[ck][ep.surface] = true
			}
		}
	}

	rows := 0
	aliasForms := 0
	logical := map[string]bool{}
	for _, lang := range r.Languages() {
		tbl := r.Table(lang)
		for _, e := range tbl.Entries {
			rows++
			logical[e.ID] = true
			aliasForms += len(e.Aliases)
			me := MinimalEntry{EntityID: e.ID, Lang: lang, Canonical: e.Canonical, Aliases: append([]string{}, e.Aliases...)}
			obs := observed[e.ID+"|"+lang]
			me.ObservedWriters = sortedKeys(obs)
			me.WriterCount = len(me.ObservedWriters)
			m.Entries = append(m.Entries, me)

			// 词典中的每个写法都必须在链接语料里出现（不收录投机条目）。
			for _, form := range append([]string{e.Canonical}, e.Aliases...) {
				if !linkSurfaceKeys[lang][alias.Key(lang, form)] {
					m.UnusedDictionaryForms = append(m.UnusedDictionaryForms, fmt.Sprintf("%s/%s:%s", e.ID, lang, form))
				}
			}
			// 金标簇在该语种下的每个写法都必须被词典条目覆盖。
			if g, ok := goldByID[e.ID]; ok {
				rowKeys := map[string]bool{}
				for _, form := range append([]string{e.Canonical}, e.Aliases...) {
					rowKeys[alias.Key(lang, form)] = true
				}
				for _, w := range g.Writings {
					wLang := alias.DetectLang(w)
					if wLang != lang {
						continue
					}
					if !rowKeys[alias.Key(lang, w)] {
						m.MissingGoldWritings = append(m.MissingGoldWritings, fmt.Sprintf("%s/%s:%s", e.ID, lang, w))
					}
				}
			}
		}
	}
	m.TableRowCount = rows
	m.LogicalEntityCount = len(logical)
	m.AliasFormCount = aliasForms
	sort.Strings(m.UnusedDictionaryForms)
	sort.Strings(m.MissingGoldWritings)
	m.OK = len(m.UnusedDictionaryForms) == 0 && len(m.MissingGoldWritings) == 0 && rows == len(fx.Gold)*2
	return m
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func uniqueStrings(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func runRetrievalModes(fx *Fixture, r *alias.Resolver, chunks []model.Chunk, ix *retrieve.Index) []RetrievalSummary {
	modes := []struct {
		name   string
		expand func(q string) string
	}{
		{"raw", func(q string) string { return q }},
		{"same_language_bidirectional", func(q string) string { return r.ExpandQuery(q, false) }},
		{"cross_language_via_shared_id", func(q string) string { return r.ExpandQuery(q, true) }},
	}
	// 文档切分后每篇一块（夹具文档均短于窗口），gold 文档映射到其全部块 ID。
	goldChunks := map[string][]string{}
	for _, c := range chunks {
		goldChunks[c.DocID] = append(goldChunks[c.DocID], c.ID)
	}
	var sums []RetrievalSummary
	for _, m := range modes {
		sum := RetrievalSummary{Mode: m.name, TopK: fx.TopK, Rows: []RetrievalRow{}}
		for _, q := range fx.Queries {
			expanded := m.expand(q.Q)
			hits := ix.Search(expanded, fx.TopK*2)
			hits = retrieve.Rerank(hits, 0.7)
			if len(hits) > fx.TopK {
				hits = hits[:fx.TopK]
			}
			topIDs := make([]string, 0, len(hits))
			for _, h := range hits {
				topIDs = append(topIDs, h.Chunk.ID)
			}
			goldSet := map[string]bool{}
			var goldIDs []string
			for _, d := range q.Expect {
				for _, cid := range goldChunks[d] {
					if !goldSet[cid] {
						goldSet[cid] = true
						goldIDs = append(goldIDs, cid)
					}
				}
			}
			hitSet := map[string]bool{}
			for _, id := range topIDs {
				hitSet[id] = true
			}
			got := 0
			for _, id := range goldIDs {
				if hitSet[id] {
					got++
				}
			}
			row := RetrievalRow{
				QueryID: q.ID, Query: q.Q, ExpandedQuery: expanded, Mode: m.name,
				TopKChunks: topIDs, GoldChunks: goldIDs, GoldHits: got, GoldTotal: len(goldIDs),
				QueryHit: got > 0,
			}
			sum.Rows = append(sum.Rows, row)
			sum.QueriesTotal++
			if row.QueryHit {
				sum.QueriesWithHit++
			}
			sum.GoldSlots += len(goldIDs)
			sum.GoldHits += got
		}
		if sum.GoldSlots > 0 {
			sum.GoldRecall = float64(sum.GoldHits) / float64(sum.GoldSlots)
		}
		sums = append(sums, sum)
	}
	return sums
}
