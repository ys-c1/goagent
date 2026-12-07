// Package evaldata 提供离线评测用的确定性合成语料与标注查询，
// 供 cmd/eval 与 cmd/orderstudy 共用，保证两组实验在同一份数据上得出结论。
package evaldata

import (
	"fmt"
	"math/rand"

	"goagent/internal/model"
)

// Topic 是一个合成主题。
type Topic struct {
	Name  string
	Vocab []string // 主题专属词，制造路间差异
}

// Topics 是六个主题的固定词表。
var Topics = []Topic{
	{"计费", []string{"计费", "账单", "租户", "扣费", "退费", "幂等键", "429", "限流", "周期", "对账"}},
	{"存储", []string{"存储", "分片", "副本", "一致性", "快照", "压缩", "迁移", "扩容", "索引", "冷数据"}},
	{"权限", []string{"权限", "角色", "授权", "审计", "令牌", "吊销", "最小权限", "策略", "登录", "多因子"}},
	{"流式", []string{"流式", "增量", "断线", "重连", "游标", "心跳", "背压", "缓冲", "通道", "超时"}},
	{"图谱", []string{"图谱", "实体", "关系", "多跳", "邻接", "遍历", "环保护", "度数", "子图", "路径"}},
	{"离线", []string{"离线", "回填", "批次", "重跑", "分区", "水位", "校验", "归档", "调度", "血缘"}},
}

var templates = []string{
	"%s相关规则：%s、%s与%s按主题统一管理，出现异常时优先排查%s。",
	"关于%s，系统通过%s、%s和%s协同处理，%s是首要检查项。",
	"%s场景下，%s配合%s完成%s流程，任何%s问题都会触发告警。",
	"%s运维手册：关注%s、%s、%s三类指标，%s异常需立即介入。",
}

// Corpus 是合成语料。TopicOf 为 -1 表示干扰块（对任何主题查询都不相关）。
type Corpus struct {
	Chunks  []model.Chunk
	TopicOf map[string]int
}

// BuildCorpus 生成 6 主题 × perTopic 个事实块，外加每主题 3 个干扰块。
func BuildCorpus(rng *rand.Rand, perTopic int) Corpus {
	var chunks []model.Chunk
	topicOf := map[string]int{}
	id := 0
	for ti, tp := range Topics {
		for j := 0; j < perTopic; j++ {
			tpl := templates[rng.Intn(len(templates))]
			v := shuffle(rng, tp.Vocab)
			text := fmt.Sprintf(tpl, tp.Name, v[0], v[1], v[2], v[3])
			if rng.Float64() < 0.25 {
				other := Topics[rng.Intn(len(Topics))].Vocab
				text += " 附注：" + other[rng.Intn(len(other))] + "流程另行约定。"
			}
			cid := fmt.Sprintf("c%03d", id)
			chunks = append(chunks, model.Chunk{ID: cid, DocID: "kb", Text: text})
			topicOf[cid] = ti
			id++
		}
	}
	// 干扰块：堆砌主题名这类高频低 idf 词、避开判别性专属词，
	// 词法路易被词频抬分骗到，idf 加权的模糊路受影响小。
	for ti, tp := range Topics {
		fakeTopic := (ti + 2) % len(Topics)
		for d := 0; d < 3; d++ {
			text := fmt.Sprintf(
				"%s归档：本条为%s场景记录，%s流程的通用备注，%s侧线信息，%s台账备查。",
				tp.Name, Topics[fakeTopic].Name, tp.Name,
				Topics[fakeTopic].Name, tp.Name,
			)
			cid := fmt.Sprintf("d%03d", id)
			chunks = append(chunks, model.Chunk{ID: cid, DocID: "distractor", Text: text})
			topicOf[cid] = -1
			id++
		}
	}
	return Corpus{Chunks: chunks, TopicOf: topicOf}
}

// Query 是一条标注查询，Topic 为相关主题下标，Kind 为难度类别。
type Query struct {
	Text  string
	Topic int
	Kind  string // exact / reform / noisy
}

// BuildQueries 生成 6 主题 × 3 难度 × perKind 条查询。
func BuildQueries(rng *rand.Rand, perKind int) []Query {
	var qs []Query
	for ti, tp := range Topics {
		v := shuffle(rng, tp.Vocab)
		for k := 0; k < perKind; k++ {
			qs = append(qs, Query{
				Text:  fmt.Sprintf("%s的%s和%s怎么处理", tp.Name, v[0], v[1]),
				Topic: ti, Kind: "exact",
			})
			qs = append(qs, Query{
				Text:  fmt.Sprintf("排查%s问题时首先检查哪个环节", v[2]),
				Topic: ti, Kind: "reform",
			})
			noise := Topics[(ti+1+rng.Intn(len(Topics)-1))%len(Topics)].Vocab
			qs = append(qs, Query{
				Text:  fmt.Sprintf("%s与%s的%s流程对比", tp.Name, noise[0], v[3]),
				Topic: ti, Kind: "noisy",
			})
		}
	}
	return qs
}

func shuffle(rng *rand.Rand, in []string) []string {
	out := append([]string(nil), in...)
	rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
