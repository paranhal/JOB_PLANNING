package handler

import (
	"fmt"
	"strings"
)

// 95-262 #6: 여러 날 업무에서 일부 날짜만 완료(「오늘까지만 완료」 등)된 카드에 「부분완료 n/N일」 칩을 붙인다.
// 업무 전체 상태(진행중 등)는 바꾸지 않는다. 완료·취소 업무와 하루 업무에는 붙이지 않는다.

func partialDayLabel(done, total int) string {
	return fmt.Sprintf("부분완료 %d/%d일", done, total)
}

// stampPartialDays 칸반 목록·일정 목록(boardItem)용.
func stampPartialDays(h *WorkboardHandler, items []boardItem) {
	if h == nil || h.repo == nil || len(items) == 0 {
		return
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		if id := strings.TrimSpace(it.Task.TaskID); id != "" {
			ids = append(ids, id)
		}
	}
	sum := h.repo.PartialDaySummaries(ids)
	for i := range items {
		if s, ok := sum[items[i].Task.TaskID]; ok {
			items[i].PartialDays, items[i].PartialTotal = s.Done, s.Total
			items[i].PartialLabel = partialDayLabel(s.Done, s.Total)
		}
	}
}

// stampRegisterPartialDays 일정표(일일 업무 등록·보드의 시간표)의 WBCard 용.
func (h *WorkboardHandler) stampRegisterPartialDays(cols []RegisterDayColumn) {
	if h == nil || h.repo == nil {
		return
	}
	var ids []string
	for _, col := range cols {
		for _, b := range col.Blocks {
			if id := strings.TrimSpace(b.Card.TaskID); id != "" {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	sum := h.repo.PartialDaySummaries(ids)
	for ci := range cols {
		for bi := range cols[ci].Blocks {
			c := &cols[ci].Blocks[bi].Card
			if s, ok := sum[c.TaskID]; ok {
				c.PartialDays = s.Done
				c.PartialLabel = partialDayLabel(s.Done, s.Total)
			}
		}
	}
}
