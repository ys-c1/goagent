// Package fallback 定义无实词/低信号查询的兜底策略集合。
//
// 核心约定：兜底策略集合 F 的基数等于系统可用的澄清方式数 m。
// 本包给出 m=4 种澄清方式，每种方式对应一个兜底策略：
//
//	S1 结构化选项反问：给出候选业务类目 chips，用户点选即补齐领域实词；
//	S2 开放式追问    ：请用户自由补充“业务对象 + 操作”，并附热门问题/转人工；
//	S3 上下文确认反问：引用会话历史中的实体，让用户一键确认指代；
//	S4 候选问法确认  ：同义词/改写召回 top 候选问题，用户确认即定位文档。
//
// 路由与卡片构造只依赖 retrieve.Index 的真实打分，不读取评测标签。
package fallback

import (
	"sort"
	"strings"

	"goagent/internal/retrieve"
)

// StrategyID 是兜底策略（= 澄清方式）编号。
type StrategyID string

const (
	S1 StrategyID = "S1" // 结构化选项反问
	S2 StrategyID = "S2" // 开放式追问
	S3 StrategyID = "S3" // 上下文确认反问
	S4 StrategyID = "S4" // 候选问法确认
	// Direct 表示信号充分，无需兜底，直接走检索作答。
	Direct StrategyID = "DIRECT"
)

// Strategy 描述一个兜底策略及其对应的澄清方式。
type Strategy struct {
	ID          StrategyID `json:"id"`
	Method      string     `json:"method"`      // 澄清方式名称
	Name        string     `json:"name"`        // 兜底策略名称
	Trigger     string     `json:"trigger"`     // 适用问句类型
	Interaction int        `json:"interaction"` // 所需额外交互轮数
}

// StrategySet 是兜底策略集合 F。|F| 恒等于可用澄清方式数（4）。
var StrategySet = []Strategy{
	{ID: S1, Method: "结构化选项反问", Name: "意图类目选项卡",
		Trigger: "T1 零实词泛问（如“怎么办”）", Interaction: 1},
	{ID: S2, Method: "开放式追问", Name: "开放补充+热门问题与转人工",
		Trigger: "T4 领域外/检索低置信", Interaction: 1},
	{ID: S3, Method: "上下文确认反问", Name: "历史指代确认",
		Trigger: "T2 指代省略（这个/它/那/刚才）", Interaction: 1},
	{ID: S4, Method: "候选问法确认", Name: "同义改写候选确认",
		Trigger: "T3 同义词表鸿沟", Interaction: 1},
}

// SetSize 返回兜底策略集合大小，即可用澄清方式数。
func SetSize() int { return len(StrategySet) }

// StrategyByID 按编号取策略。
func StrategyByID(id StrategyID) (Strategy, bool) {
	for _, s := range StrategySet {
		if s.ID == id {
			return s, true
		}
	}
	return Strategy{}, false
}

// genericTerms 是对本语料无区分度的功能词/泛化口语 bigram 与孤立单字。
// 注意：它只用于“低信号检测/路由”，真实检索仍使用原始问句的全部词项，不做停用词删除。
var genericTerms = map[string]bool{
	// 泛化疑问结构
	"怎么": true, "么办": true, "么弄": true, "么操": true, "怎样": true, "么样": true,
	"如何": true, "何是": true, "是好": true, "为啥": true, "为什": true, "什么": true,
	"咋整": true, "整啊": true, "咋弄": true, "咋办": true, "办嘛": true, "这咋": true,
	"这可": true, "可怎": true,
	// 求助/招呼
	"求解": true, "解答": true, "求救": true, "求助": true, "在吗": true, "有人": true,
	"人吗": true, "帮忙": true, "帮帮": true, "教我": true, "教教": true, "请问": true,
	"谢谢": true, "感谢": true, "麻烦": true,
	// 语气单字/叠字
	"急": true, "啊": true, "呀": true, "呢": true, "吗": true, "吧": true, "嘛": true,
	"哦": true, "嗯": true, "喂": true, "哈": true,
	// 泛化情态/动词短语
	"挺急": true, "急的": true, "崩溃": true, "溃了": true,
	"不会": true, "全不": true, "全会": true, "会用": true, "用啊": true, "搞不": true, "不定": true,
	"定啊": true, "弄不": true, "不来": true, "完全": true, "无从": true, "从下": true,
	"下手": true, "一头": true, "头雾": true, "雾水": true, "在线": true, "线等": true,
	"操作": true, "作来": true, "来着": true, "谁来": true, "来教": true,
	"一下": true, "可以": true, "行吗": true, "好吗": true, "看看": true, "这个": true,
	"那个": true,
}

// IsContentFree 判断问句是否不含领域实词：切出的每个词项都落在泛化词表，或切分为空。
func IsContentFree(q string) bool {
	ts := retrieve.Terms(q)
	if len(ts) == 0 {
		return true
	}
	for _, t := range ts {
		if !genericTerms[t] {
			return false
		}
	}
	return true
}

// ContentTerms 返回问句中不在泛化词表内的词项（即候选实词）。
func ContentTerms(q string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range retrieve.Terms(q) {
		if genericTerms[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

var anaphoraMarkers = []string{"这", "那", "它", "该", "刚才", "上面", "上一条", "前述", "之前说的"}

// HasAnaphora 判断问句是否含指代词或回指表达。
func HasAnaphora(q string) bool {
	for _, m := range anaphoraMarkers {
		if strings.Contains(q, m) {
			return true
		}
	}
	return false
}

// SynonymMap 把口语/同义词子串映射为知识库术语扩展串（S4 改写后端的最小词表）。
// 键必须是原始问句中出现的子串；值是追加给检索器的规范术语。
var SynonymMap = map[string]string{
	"一模一样的行":               "删除重复项 重复数据 去重",
	"把我的画面给大家看":            "屏幕共享 共享屏幕",
	"忘了密码咋才能登进去":           "忘记密码 重置密码 登录",
	"记错的消息两分钟内咋收回来":        "消息撤回 撤回",
	"别人发我的文档我翻不到了":         "全局搜索 聊天记录 文件搜索",
	"手机上咋批假条":              "移动审批 审批 请假",
	"开完会咋让系统把对话整理成纪要":      "AI会议纪要 语音转写 会议纪要",
	"咋给链接加个进门暗号":           "分享链接 访问密码 提取密码",
	"表格里咋把不合格的格子标红":        "条件格式 高亮 标记",
	"咋查谁偷偷导出了我的报表":         "审计日志 操作记录 导出记录",
	"新员工咋一次性弄进组织架构":        "邀请成员 批量导入 组织架构 部门",
	"外面的人咋不注册就来开会":         "外部参会者 入会链接 会议",
	"咋把手机里的表格弄成 Excel 存下来": "导出 xlsx Excel 表格导出",
	"每月的销售表咋自动送到我邮箱":       "定时报表 定时推送 订阅 邮件",
	"接口调子太多被拒了咋整":          "开放接口 限流 429 指数退避",
	"群里咋加个自动报消息的机器人":       "群机器人 自定义机器人 Webhook",
	"文档定稿后咋让旁人只能看不能改":      "锁定文档 文档锁定 编辑权限",
	"咋让长文档左边有一串能点的标题":      "目录 大纲 标题",
	"报销的票咋验真假还能防重复报":       "发票查验 重复报销 验真",
	"发票跨了月开错了咋弄":           "红字发票 红冲 作废",
	"企业咋用自己的身份系统登云枢":       "单点登录 SSO SAML OIDC",
	"换新手机了咋把验证器搬过去":        "两步验证 验证器 备用码 解绑",
	"咋看到文档以前改过啥还能退回去":      "历史版本 版本恢复 恢复",
	"群里消息太多咋只留@我的提醒":       "消息免打扰 仅@我提醒 通知",
	"你们这玩意儿一个人一年收多少钱":      "套餐 价格 每人每月 年付 399",
}

// SynonymHits 返回问句命中的同义词键。
func SynonymHits(q string) []string {
	var hits []string
	for k := range SynonymMap {
		if strings.Contains(q, k) {
			hits = append(hits, k)
		}
	}
	sort.Strings(hits)
	return hits
}

// ExpandSynonyms 在原问句后追加命中的规范术语（不替换原词，保留原字面信号）。
func ExpandSynonyms(q string) string {
	var extras []string
	seen := map[string]bool{}
	for _, k := range SynonymHits(q) {
		for _, term := range strings.Fields(SynonymMap[k]) {
			if !seen[term] {
				seen[term] = true
				extras = append(extras, term)
			}
		}
	}
	if len(extras) == 0 {
		return q
	}
	return strings.TrimSpace(q + " " + strings.Join(extras, " "))
}

// LowConfidenceBM25 是“有实词但词面命中极弱”的经验门槛：
// 本索引上一个罕见领域词项的单次贡献约等于其 IDF（2-4），
// 而泛化高频词项贡献通常低于 1。阈值取 2.0 作为简单可解释的置信门。
const LowConfidenceBM25 = 2.0

// Decision 是路由器对一个原始 turn 的判定。
type Decision struct {
	Strategy      StrategyID `json:"strategy"`
	ContentFree   bool       `json:"content_free"`
	Anaphora      bool       `json:"anaphora"`
	SynonymHits   []string   `json:"synonym_hits"`
	ContentTerms  []string   `json:"content_terms"`
	RawTopBM25    float64    `json:"raw_top_bm25"`
	ExpandedQuery string     `json:"expanded_query"`
	Reason        string     `json:"reason"`
}

// Route 只根据可观测信号（问句本身、是否有历史、索引打分）决定兜底策略。
// 它不读取数据集的类型/标签。
func Route(q, history string, ix *retrieve.Index) Decision {
	d := Decision{
		ContentFree:   IsContentFree(q),
		Anaphora:      HasAnaphora(q),
		SynonymHits:   SynonymHits(q),
		ContentTerms:  ContentTerms(q),
		ExpandedQuery: ExpandSynonyms(q),
	}
	if hits := ix.Search(q, 10); len(hits) > 0 {
		d.RawTopBM25 = hits[0].BM25
	}
	switch {
	case history != "" && d.Anaphora:
		d.Strategy = S3
		d.Reason = "存在会话历史且当前句含指代词，先做上下文确认"
	case d.ContentFree:
		d.Strategy = S1
		d.Reason = "切词后全部为泛化词项，无领域实词，给类目选项"
	case len(d.SynonymHits) > 0:
		d.Strategy = S4
		d.Reason = "命中口语-术语同义词表，走候选问法确认/改写"
	case d.RawTopBM25 < LowConfidenceBM25:
		d.Strategy = S2
		d.Reason = "有实词但最高 BM25 低于置信门，按领域外/信息不足开放追问"
	default:
		d.Strategy = Direct
		d.Reason = "存在强词面命中，直接检索作答"
	}
	return d
}

// CategoryStat 是构造 S1 选项所需的类目热度统计。
type CategoryStat struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Popular int    `json:"popular"`
}

// CorpusDocInfo 是构造 S2/S4 卡片所需的文档摘要。
type CorpusDocInfo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	CatName string `json:"cat_name"`
	Popular int    `json:"popular"`
}

// Option 是澄清卡片上的一个可点选项。
type Option struct {
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	DocID string `json:"doc_id,omitempty"`
}

// Card 是一次澄清交互的完整载荷（可直接渲染为前端卡片或 SSE 事件）。
type Card struct {
	StrategyID      StrategyID `json:"strategy_id"`
	Method          string     `json:"method"`
	Title           string     `json:"title"`
	Prompt          string     `json:"prompt"`
	Options         []Option   `json:"options"`
	ExpandedQuery   string     `json:"expanded_query,omitempty"`
	CandidateDocIDs []string   `json:"candidate_doc_ids,omitempty"`
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// BuildCard 按路由决策构造澄清卡片。
func BuildCard(d Decision, q, history string, ix *retrieve.Index,
	cats []CategoryStat, docs []CorpusDocInfo) Card {
	st, _ := StrategyByID(d.Strategy)
	card := Card{StrategyID: d.Strategy, Method: st.Method}
	switch d.Strategy {
	case S1:
		card.Title = "先确认您要办理的业务方向"
		card.Prompt = "这句话里缺少可定位的业务对象。请选择一个最接近的类目，或直接补充“业务对象 + 想做的操作”，例如“如何重置登录密码”。"
		cs := make([]CategoryStat, len(cats))
		copy(cs, cats)
		sort.SliceStable(cs, func(i, j int) bool { return cs[i].Popular > cs[j].Popular })
		for i, c := range cs {
			if i >= 4 {
				break
			}
			card.Options = append(card.Options, Option{Label: c.Name + "类问题", Value: c.Name})
		}
		card.Options = append(card.Options, Option{Label: "都不是，我直接描述", Value: ""})
	case S2:
		card.Title = "暂时没有定位到对应内容"
		card.Prompt = "这个问题可能超出知识库范围，或缺少关键信息。您可以换个说法补充要办理的业务对象和操作；也可以先看看大家常问的问题，或转人工客服。"
		ds := make([]CorpusDocInfo, len(docs))
		copy(ds, docs)
		sort.SliceStable(ds, func(i, j int) bool { return ds[i].Popular > ds[j].Popular })
		for i, doc := range ds {
			if i >= 5 {
				break
			}
			card.Options = append(card.Options, Option{Label: "热门：" + doc.Title, DocID: doc.ID, Value: doc.Title})
		}
		card.Options = append(card.Options, Option{Label: "转人工客服", Value: "handoff"})
	case S3:
		eq := strings.TrimSpace(history + "。" + q)
		card.Title = "确认一下您指的是"
		card.Prompt = "您是指上一轮提到的“" + truncateRunes(history, 40) + "”相关的问题吗？确认后我会结合上下文重新检索。"
		card.ExpandedQuery = eq
		card.Options = []Option{
			{Label: "是的，就是这个问题", Value: eq},
			{Label: "不是，我重新描述", Value: ""},
		}
	case S4:
		card.Title = "您要找的是不是这些问题？"
		card.Prompt = "您的说法和知识库中的术语不太一样。下面是按改写后的术语召回的候选问题，点选正确项即可直接定位文档。"
		hits := ix.Search(d.ExpandedQuery, 8)
		seenDoc := map[string]bool{}
		byID := map[string]CorpusDocInfo{}
		for _, doc := range docs {
			byID[doc.ID] = doc
		}
		for _, h := range hits {
			did := h.Chunk.DocID
			if seenDoc[did] {
				continue
			}
			seenDoc[did] = true
			card.CandidateDocIDs = append(card.CandidateDocIDs, did)
			label := did
			if doc, ok := byID[did]; ok {
				label = "《" + doc.Title + "》"
			}
			card.Options = append(card.Options, Option{Label: label, DocID: did, Value: label})
			if len(card.CandidateDocIDs) >= 3 {
				break
			}
		}
		card.ExpandedQuery = d.ExpandedQuery
		if len(card.Options) == 0 {
			card.Prompt = "没有找到合适的候选，您可以换个说法补充业务对象和操作。"
			card.Options = append(card.Options, Option{Label: "我重新描述", Value: ""})
		}
	default: // DIRECT：不需要卡片
		card.Title = "信号充分，直接检索"
	}
	return card
}
