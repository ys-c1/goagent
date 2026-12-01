package eval

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

// SelectPanel 在一次运行的评分结果中，按场景分层、固定种子抽取复核面板。
func SelectPanel(scored []ScoredSample, perScenario int, seed int64) []ScoredSample {
	byScn := map[string][]ScoredSample{}
	for _, sc := range scored {
		byScn[sc.Sample.Scenario] = append(byScn[sc.Sample.Scenario], sc)
	}
	var panel []ScoredSample
	for _, sd := range Scenarios {
		rows := byScn[sd.ID]
		if len(rows) == 0 {
			continue
		}
		r := rand.New(rand.NewSource(seed + int64(scenarioOrder(sd.ID))*7919))
		r.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
		n := perScenario
		if n > len(rows) {
			n = len(rows)
		}
		panel = append(panel, rows[:n]...)
	}
	sort.Slice(panel, func(i, j int) bool { return panel[i].Sample.ID < panel[j].Sample.ID })
	return panel
}

// ReviewPanel 以独立的严格复核规则对面板逐条复核。
//
// 这是示例环境中“人工复核工位”的确定性代行：真实流程里同一面板由人工标注员
// 对照封存参考答案裁决；本沙盒用显式 rubric 复现人工判据——
// 每个必需槽位必须（1）出现在系统答案中，（2）能在本次检索证据中找到出处，
// 且答案不得残留缺失标记。作者另对少量样本做了真实逐案抽查（见报告附件）。
func ReviewPanel(panel []ScoredSample, answers map[string]AnswerResult, runKey string) []ReviewRecord {
	records := make([]ReviewRecord, 0, len(panel))
	for _, sc := range panel {
		ar := answers[sc.Sample.ID]
		rec := ReviewRecord{
			SampleID:   sc.Sample.ID,
			Scenario:   sc.Sample.Scenario,
			UserID:     sc.Sample.UserID,
			RunKey:     runKey,
			AutoExact:  sc.Exact,
			SlotChecks: map[string]bool{},
		}
		allOK := true
		var missing []string
		for _, sl := range sc.Sample.Slots {
			inAnswer := strings.Contains(sc.AnswerText, sl.Value)
			inEvidence := containsAnyText(ar.EvidenceTexts, sl.Value)
			ok := inAnswer && inEvidence
			rec.SlotChecks[sl.Name] = ok
			if !ok {
				allOK = false
				missing = append(missing, fmt.Sprintf("%s(答案=%v,证据=%v)", sl.Name, inAnswer, inEvidence))
			}
		}
		if strings.Contains(sc.AnswerText, "【未获取】") {
			allOK = false
			missing = append(missing, "答案残留缺失标记")
		}
		rec.ReviewVerdict = allOK
		rec.Grounded = allOK
		if allOK {
			rec.Reason = "全部槽位与封存参考答案一致且证据可追溯"
		} else {
			rec.Reason = "复核不通过：" + strings.Join(missing, "; ")
		}
		records = append(records, rec)
	}
	return records
}

func containsAnyText(texts []string, sub string) bool {
	for _, t := range texts {
		if strings.Contains(t, sub) {
			return true
		}
	}
	return false
}

func reviewRecordMap(records []ReviewRecord) map[string]ReviewRecord {
	m := make(map[string]ReviewRecord, len(records))
	for _, r := range records {
		m[r.SampleID] = r
	}
	return m
}
