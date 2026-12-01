// Command trimdemo 打印工具输出裁剪的对照日志：同一个 80 字节结果，
// 分别按长度与按结构段裁剪，覆盖 40/60/80/200 四组长度与三段策略。
package main

import (
	"fmt"
	"strconv"
	"strings"

	"goagent/internal/tooltrim"
)

const (
	s1 = "工具：query_metrics\n"
	s2 = "参数：tenant=acme, window=5m\n"
	s3 = "结论：限流触发。\n"
)

func main() {
	text := s1 + s2 + s3
	segs := tooltrim.Split(text)
	pols := tooltrim.Policies(segs)

	fmt.Printf("tool output: %d bytes, %d segments, %d policies\n", len(text), len(segs), len(pols))
	for i, s := range segs {
		fmt.Printf("  seg[%d] bytes=[%d,%d) %q\n", i, s.Start, s.End, s.Text)
	}

	for _, L := range []int{60, 200} {
		fmt.Printf("\n== length %d ==\n", L)
		c := tooltrim.TrimByLength(text, L)
		full, rate := tooltrim.KeyRetention(text, c.Text, s3)
		fmt.Printf("length    kept=%3d segs=%v midLine=%v key=%v rate=%.2f cut=%d text=%q\n",
			c.KeptBytes, c.KeptSegments, c.MidLine, full, rate, c.CutOffset, c.Text)
		for _, p := range pols {
			c := tooltrim.TrimByStructure(text, L, p)
			full, rate := tooltrim.KeyRetention(text, c.Text, s3)
			fmt.Printf("structure %-2s kept=%3d segs=%v midLine=%v key=%v rate=%.2f cut=%d text=%q\n",
				p.Name, c.KeptBytes, c.KeptSegments, c.MidLine, full, rate, c.CutOffset, c.Text)
		}
	}

	fmt.Println("\n== loss table ==")
	fmt.Println("len  base  loss_by_policy  total  deviation")
	for _, L := range []int{40, 60, 80, 200} {
		base := 0
		if ok, _ := tooltrim.KeyRetention(text, tooltrim.TrimByLength(text, L).Text, s3); !ok {
			base = 1
		}
		var lost []string
		total, dev := base, 0
		for _, p := range pols {
			_, r := tooltrim.KeyRetention(text, tooltrim.TrimByStructure(text, L, p).Text, s3)
			d := 0
			if r < 1 {
				lost = append(lost, p.Name)
				d = 1
			}
			total += d
			dev += d - base
		}
		fmt.Printf("%3d  %4d  %-14s  %5d  %+d\n", L, base, strings.Join(lost, ","), total, dev)
		if total > 1 {
			fmt.Printf("  over-loss @len=%d: ", L)
			parts := []string{"length loss=" + strconv.Itoa(base) + " delta=+0"}
			for _, p := range pols {
				_, r := tooltrim.KeyRetention(text, tooltrim.TrimByStructure(text, L, p).Text, s3)
				d := 0
				if r < 1 {
					d = 1
				}
				parts = append(parts, fmt.Sprintf("%s loss=%d delta=%+d", p.Name, d, d-base))
			}
			fmt.Println(strings.Join(parts, " | "))
		}
	}
}
