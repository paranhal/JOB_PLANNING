package repository

import (
	"strings"

	"customer-support/internal/model"
)

// ApplyASActionSetTimes 95-262 #11: AS 조치(작업일·시작·소요)를 일정표 업무에 반영한다.
//   - 조치 한 건마다 실제 구간(source=as_action) 하나. 다시 저장하면 이 구간만 갈아 끼운다(직접 입력·실시간 구간은 건드리지 않는다).
//   - 업무의 작업일·시작·종료·소요는 조치 시각 기준: 첫 작업일의 조치들 시작~종료 범위, 소요는 그날 조치 소요의 합.
//   - 다른 업무와 겹쳐도 막지 않는다(#9). 시각이 있는 조치가 없으면 아무것도 바꾸지 않는다(종전 동작).
//   - onlyIfMissing 이면 업무에 시작 시각이 없을 때만 채운다(일일 정리가 일정표에서 옮긴 시각을 되돌리지 않게).
func (r *WBRepo) ApplyASActionSetTimes(asID string, onlyIfMissing bool) error {
	asID = strings.TrimSpace(asID)
	if r == nil || r.db == nil || asID == "" {
		return nil
	}
	main, err := r.GetTaskBySource(model.WBSourceAS, asID)
	if err != nil || main == nil {
		return err
	}
	if onlyIfMissing && strings.TrimSpace(main.StartTime) != "" {
		return nil
	}
	rows, err := r.db.Query(`SELECT COALESCE(work_date,''), COALESCE(start_time,''), COALESCE(duration_min,0), COALESCE(end_time,'')
		  FROM as_action_sets
		 WHERE as_id=? AND TRIM(COALESCE(work_date,''))!='' AND TRIM(COALESCE(start_time,''))!=''
		 ORDER BY work_date, start_time, seq`, asID)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil
		}
		return err
	}
	var segs []model.WorkTaskSegment
	for rows.Next() {
		var date, st, en string
		var dur int
		if rows.Scan(&date, &st, &dur, &en) != nil {
			continue
		}
		date, st, en = strings.TrimSpace(date), model.ClockHHMM(st), model.ClockHHMM(en)
		if model.RequireAppDateYear(date) != nil || model.ParseHHMMMinutes(st) < 0 {
			continue
		}
		sm := model.ParseHHMMMinutes(st)
		if model.ParseHHMMMinutes(en) <= sm { // 종료가 없거나 이상하면 소요로 계산한다
			if dur <= 0 {
				dur = 30
			}
			end := sm + dur
			if end > 23*60+59 {
				end = 23*60 + 59
			}
			en = model.FormatHHMMMinutes(end)
		}
		dur = model.DurationFromTimes(st, en)
		if dur <= 0 {
			continue
		}
		segs = append(segs, model.WorkTaskSegment{
			Kind: model.SegKindActual, Scope: model.SegScopeCommon, WorkDate: date,
			StartTime: st, EndTime: en, DurationMin: dur, Source: model.SegSourceASAction,
		})
	}
	rows.Close()
	if len(segs) == 0 {
		return nil
	}
	// 실제 구간: 이 기능이 만든 것만 갈아 끼운다.
	if _, err := r.db.Exec(`DELETE FROM work_task_segments WHERE task_id=? AND kind=? AND source=?`,
		main.TaskID, model.SegKindActual, model.SegSourceASAction); err != nil {
		return err
	}
	var seq int
	_ = r.db.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM work_task_segments WHERE task_id=? AND kind=?`,
		main.TaskID, model.SegKindActual).Scan(&seq)
	for _, s := range segs {
		seq++
		if err := r.insertSegment(main.TaskID, model.SegKindActual, seq, s); err != nil {
			return err
		}
	}
	// 업무 일정: 첫 작업일 기준.
	day0 := segs[0].WorkDate
	start, end, total := "", "", 0
	for _, s := range segs {
		if s.WorkDate != day0 {
			continue
		}
		if start == "" || s.StartTime < start {
			start = s.StartTime
		}
		if s.EndTime > end {
			end = s.EndTime
		}
		total += s.DurationMin
	}
	last := segs[len(segs)-1].WorkDate
	due := strings.TrimSpace(main.DueDate)
	if due == "" || due < last {
		due = last
	}
	if due < day0 {
		due = day0
	}
	_, err = r.db.Exec(`UPDATE work_tasks SET work_date=?, due_date=?, start_time=?, end_time=?, duration_min=?,
		updated_at=datetime('now','localtime') WHERE task_id=?`, day0, due, start, end, total, main.TaskID)
	return err
}
