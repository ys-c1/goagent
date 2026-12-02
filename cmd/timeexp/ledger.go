package main

import (
	"fmt"
	"time"

	"goagent/internal/chunk"
	"goagent/internal/model"
)

// Record 是台账中的一条按日经营记录，同时对应一个经真实 chunk.Split 切出的块。
type Record struct {
	Date    time.Time   `json:"-"`
	DateStr string      `json:"date"`
	Doy     int         `json:"doy"`
	Revenue int         `json:"revenue_yuan"` // 营收（元），公式 1000 + doy*10，便于独立复算
	Orders  int         `json:"orders"`       // 订单数，doy%30+5
	ChunkID string      `json:"chunk_id"`
	Chunk   model.Chunk `json:"-"`
}

// buildLedger 构造 2026-01-01..2026-12-03 共 337 条日记录。
// 每条记录作为一篇独立 Doc 走仓库真实的 chunk.Split(size=200, overlap=24)，
// 因文本短于窗口，每篇恰好产出 1 个块（ID=<docID>#0），实现记录与块 1:1。
func buildLedger(loc *time.Location) ([]Record, error) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
	end := time.Date(2026, 12, 3, 0, 0, 0, 0, loc)
	var recs []Record
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		doy := d.YearDay()
		rev := 1000 + doy*10
		orders := doy%30 + 5
		dateStr := d.Format("2006-01-02")
		docID := "rec-" + dateStr
		text := fmt.Sprintf("%s 经营数据：当日营收 %d 元，订单 %d 笔。", dateStr, rev, orders)
		cs, err := chunk.Split(model.Doc{ID: docID, Text: text}, 200, 24)
		if err != nil {
			return nil, err
		}
		if len(cs) != 1 {
			return nil, fmt.Errorf("记录 %s 切出 %d 块，期望 1", dateStr, len(cs))
		}
		recs = append(recs, Record{
			Date:    d,
			DateStr: dateStr,
			Doy:     doy,
			Revenue: rev,
			Orders:  orders,
			ChunkID: cs[0].ID,
			Chunk:   cs[0],
		})
	}
	return recs, nil
}

// totalRevenue 汇总记录营收。
func totalRevenue(rs []Record) int {
	s := 0
	for _, r := range rs {
		s += r.Revenue
	}
	return s
}

// recordsIn 返回半开区间 [start,end) 内的记录。
func recordsIn(rs []Record, start, end time.Time) []Record {
	var out []Record
	for _, r := range rs {
		if !r.Date.Before(start) && r.Date.Before(end) {
			out = append(out, r)
		}
	}
	return out
}

// dateSet 返回区间内日期字符串集合（用于成员差集）。
func dateSet(rs []Record, start, end time.Time) map[string]bool {
	m := map[string]bool{}
	for _, r := range recordsIn(rs, start, end) {
		m[r.DateStr] = true
	}
	return m
}
