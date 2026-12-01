package eval

import "goagent/internal/retrieve"

// TopKForNoise 是测噪声用的截断深度。取 10 把扩展的副作用放大，
// 召回率仍用 K=3，与线上默认 TopK 一致；两个口径分开写，不混用。
const TopKForNoise = 10

// NoiseCase 是一问在深度截断下的无关块统计。
type NoiseCase struct {
	Topic     string `json:"topic"`
	LevelName string `json:"level"`
	Query     string `json:"query"`
	Returned  int    `json:"returned"`
	Matched   int    `json:"matched"`
	Unrelated int    `json:"unrelated"`
}

// NoiseLevel 是一档的噪声均值。
type NoiseLevel struct {
	LevelName string  `json:"level"`
	MeanUnrel float64 `json:"mean_unrelated"`
	Cases     int     `json:"cases"`
}

// NoiseReport 是一条臂的深度噪声统计。
type NoiseReport struct {
	Arm       string       `json:"arm"`
	Depth     int          `json:"depth"`
	MeanUnrel float64      `json:"mean_unrelated"`
	Levels    []NoiseLevel `json:"levels"`
	Cases     []NoiseCase  `json:"cases"`
}

// RunNoise 在 TopKForNoise 个块上看扩展带回了多少无关块。
func RunNoise() []NoiseReport {
	ix := retrieve.NewIndex(Corpus)
	return []NoiseReport{
		runNoiseArm(ix, ArmBaseline, nil),
		runNoiseArm(ix, ArmExpanded, SourceOrder),
	}
}

func runNoiseArm(ix *retrieve.Index, arm string, srcs []SourceName) NoiseReport {
	rep := NoiseReport{Arm: arm, Depth: TopKForNoise}
	byLevel := map[int]*NoiseLevel{}
	for li := LevelOriginal; li <= LevelHeavy; li++ {
		byLevel[int(li)] = &NoiseLevel{LevelName: li.String()}
	}
	total := 0.0
	cases := 0
	for _, topic := range Topics {
		rel := relevantSet(topic.Relevant)
		for _, v := range topic.Variants {
			var terms []string
			if arm == ArmBaseline {
				terms = retrieve.Terms(v.Query)
			} else {
				terms = Expand(v.Query, srcs...)
			}
			hits := ix.ExpandedSearch(terms, TopKForNoise)
			unrel, matched := 0, 0
			for _, h := range hits {
				if rel[h.Chunk.ID] {
					matched++
				} else {
					unrel++
				}
			}
			rep.Cases = append(rep.Cases, NoiseCase{
				Topic: topic.ID, LevelName: v.Level.String(), Query: v.Query,
				Returned: len(hits), Matched: matched, Unrelated: unrel,
			})
			nl := byLevel[int(v.Level)]
			nl.MeanUnrel += float64(unrel)
			nl.Cases++
			total += float64(unrel)
			cases++
		}
	}
	for li := LevelOriginal; li <= LevelHeavy; li++ {
		nl := byLevel[int(li)]
		if nl.Cases > 0 {
			nl.MeanUnrel /= float64(nl.Cases)
		}
		rep.Levels = append(rep.Levels, *nl)
	}
	if cases > 0 {
		rep.MeanUnrel = total / float64(cases)
	}
	return rep
}
