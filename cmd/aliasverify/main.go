// Command aliasverify 把别名归一化前后的图谱连通分量、断链占比与检索命中数
// 摆开核对，并把机器可读指标与 Markdown 报告写入 artifacts/。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"goagent/internal/alias"
	"goagent/internal/aliasaudit"
)

func main() {
	artifactDir := flag.String("out", filepath.Join(alias.RepoRoot(), "artifacts"), "报告输出目录")
	flag.Parse()

	fx, resolver, err := aliasaudit.LoadDefaults()
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载夹具/词典失败:", err)
		os.Exit(1)
	}
	rep, err := aliasaudit.Run(fx, resolver)
	if err != nil {
		fmt.Fprintln(os.Stderr, "核对失败:", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(*artifactDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建输出目录失败:", err)
		os.Exit(1)
	}
	metricsPath := filepath.Join(*artifactDir, "alias_metrics.json")
	mdPath := filepath.Join(*artifactDir, "alias_report.md")
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "序列化指标失败:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(metricsPath, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写指标文件失败:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(mdPath, []byte(aliasaudit.RenderMarkdown(rep)), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "写报告文件失败:", err)
		os.Exit(1)
	}

	fmt.Printf("词典: %s (语种表: %v)\n", rep.DictDir, resolver.Languages())
	fmt.Printf("链接总数=%d  断链: 不归一 %d/%d = %.1f%%  ->  归一后 %d/%d = %.1f%%\n",
		rep.LinksTotal, rep.Broken.RawBroken, rep.Broken.Total, rep.Broken.RawRatio*100,
		rep.Broken.NormalizedBroken, rep.Broken.Total, rep.Broken.NormalizedRatio*100)
	fmt.Printf("折叠别名等价链接=%v  去重规范边=%d  端点路径: 正查=%d 反查兜底=%d 未收录=%d\n",
		rep.Broken.CollapsedIdentityLinks, rep.Broken.DedupCanonicalEdges,
		rep.Broken.ForwardEndpointHits, rep.Broken.ReverseEndpointHits, rep.Broken.UnknownEndpoints)
	for _, s := range rep.Stages {
		fmt.Printf("  图谱[%s]: 节点=%d 边=%d 弱连通分量=%d 最大分量=%d\n",
			s.Stage, s.Nodes, s.StoredEdges, s.WeakComponents, s.LargestComponent)
	}
	fmt.Printf("最小词典: 实体=%d 分表行=%d 别名=%d 最小性OK=%v (多余=%d 漏覆盖=%d)\n",
		rep.Minimal.LogicalEntityCount, rep.Minimal.TableRowCount, rep.Minimal.AliasFormCount,
		rep.Minimal.OK, len(rep.Minimal.UnusedDictionaryForms), len(rep.Minimal.MissingGoldWritings))
	for _, s := range rep.Retrieval {
		fmt.Printf("  检索[%s]: 查询命中=%d/%d gold块命中=%d/%d recall=%.1f%%\n",
			s.Mode, s.QueriesWithHit, s.QueriesTotal, s.GoldHits, s.GoldSlots, s.GoldRecall*100)
	}
	f := rep.Flagship
	fmt.Printf("旗舰实体 %s: 字面三节点=%v; 归一合并节点存在=%v 旧写法标签消失=%v; 队列可达 raw=%v norm=%v\n",
		f.EntityID, f.RawLiteralNodes, f.NormMergedNodeExists, f.RawLabelsAbsentNorm, f.RawReachQueue, f.NormReachQueue)
	fmt.Printf("反查兜底消融: 仅正查时三写法节点=%v 仍分裂=%v；双向归一后全部收敛到 %s\n",
		f.ForwardOnlyNodeIDs, f.ForwardOnlySplit, f.EntityID)
	fmt.Printf("已写出: %s\n        %s\n", metricsPath, mdPath)
}
