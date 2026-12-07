package repository

import (
	"strings"

	"customer-support/internal/model"
)

// PartialDaySummary 여러 날 업무에서 일자별로 완료된 날 수와 전체 일수. 95-262 #6
type PartialDaySummary struct{ Done, Total int }

// PartialDaySummaries 일부 날짜만 완료(일자별 done_pct>=100)된 미완료 여러 날 업무의 요약. 일정표·칸반 「부분완료」 칩용.
// 업무 전체가 완료·취소이거나 하루짜리이면 포함하지 않는다.
func (r *WBRepo) PartialDaySummaries(ids []string) map[string]PartialDaySummary {
	out := map[string]PartialDaySummary{}
	ids = uniqueNonEmpty(ids)
	if r == nil || r.db == nil || len(ids) == 0 {
		return out
	}
	for start := 0; start < len(ids); start += inClauseChunk {
		end := start + inClauseChunk
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := make([]interface{}, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := r.db.Query(`SELECT p.task_id, COUNT(*), COALESCE(t.work_date,''), COALESCE(t.due_date,'')
			  FROM work_task_day_progress p JOIN work_tasks t ON t.task_id=p.task_id
			 WHERE p.done_pct>=100 AND COALESCE(t.status,'') NOT IN ('complete','cancelled')
			   AND COALESCE(t.work_date,'')!='' AND COALESCE(t.due_date,'')>COALESCE(t.work_date,'')
			   AND p.work_date>=t.work_date AND p.work_date<=t.due_date
			   AND p.task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)
			 GROUP BY p.task_id`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, work, due string
			var n int
			if rows.Scan(&id, &n, &work, &due) == nil {
				if total := len(model.DatesInclusive(work, due)); total > 1 && n > 0 {
					out[id] = PartialDaySummary{Done: n, Total: total}
				}
			}
		}
		rows.Close()
	}
	return out
}
