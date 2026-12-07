package repository

import (
	"customer-support/internal/appclock"
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #11: AS 조치의 작업일·시작·소요가 일정표 업무의 시각·실제 구간에 반영된다.
func Test95_262_ASActionTimesToSchedule(t *testing.T) {
	wb, asRepo := seed165Customer(t, filepath.Join(t.TempDir(), "a262t.db"))
	db := wb.db
	sets := NewASActionSetRepo(db)
	mk := func(sym string) *model.ASReceipt {
		as := &model.ASReceipt{
			CustomerID: "C1", ReceiptChannel: "phone", Requester: "홍", Symptom: sym, Urgency: "normal", Priority: "normal",
			AssignedTo: "송은호", ReceiptDatetime: appclock.Now(), Status: "assigned", VisitScheduledDate: "2026-12-01",
		}
		if err := asRepo.Create(as); err != nil {
			t.Fatal(err)
		}
		return as
	}
	row := func(asID string) (date, st, en string, dur int) {
		if err := db.QueryRow(`SELECT COALESCE(work_date,''), COALESCE(start_time,''), COALESCE(end_time,''), COALESCE(duration_min,0)
			FROM work_tasks WHERE source_type='as' AND source_id=? AND source_role=''`, asID).Scan(&date, &st, &en, &dur); err != nil {
			t.Fatal(err)
		}
		return
	}
	segs := func(asID string) int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM work_task_segments s JOIN work_tasks t ON t.task_id=s.task_id
			WHERE t.source_id=? AND s.kind='actual' AND s.source='as_action'`, asID).Scan(&n)
		return n
	}
	// 조치 시각이 없으면 종전 동작(30분 기본, 구간 없음).
	a0 := mk("시각없음")
	if err := wb.SyncASDailyTaskFromReceipt(a0); err != nil {
		t.Fatal(err)
	}
	if _, st, _, dur := row(a0.ASID); st != "" || dur != 30 || segs(a0.ASID) != 0 {
		t.Fatalf("시각 없는 조치는 종전 동작이어야 한다: start=%q dur=%d segs=%d", st, dur, segs(a0.ASID))
	}

	// 12/1 13:00 · 1시간 → 13:00~14:00, 소요 60, 실제 구간 1건.
	as := mk("조치시각")
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	s1 := &model.ASActionSet{ASID: as.ASID, Seq: 1, State: "final", WorkDate: "2026-12-01", StartTime: "13:00", DurationMin: 60}
	if err := sets.Upsert(s1); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	if d, st, en, dur := row(as.ASID); d != "2026-12-01" || st != "13:00" || en != "14:00" || dur != 60 || segs(as.ASID) != 1 {
		t.Fatalf("조치 시각 반영: %s %s~%s %d분 segs=%d", d, st, en, dur, segs(as.ASID))
	}
	// 다시 저장해도 구간이 늘지 않는다.
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil || segs(as.ASID) != 1 {
		t.Fatalf("재저장 후 구간 %d err=%v", segs(as.ASID), err)
	}
	// 조치를 수정하면 일정이 따라 바뀐다.
	s1.StartTime, s1.DurationMin, s1.EndTime = "15:00", 90, ""
	if err := sets.Upsert(s1); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	if _, st, en, dur := row(as.ASID); st != "15:00" || en != "16:30" || dur != 90 {
		t.Fatalf("조치 수정 반영: %s~%s %d분", st, en, dur)
	}
	// 조치가 둘이면 구간 둘, 시작~종료는 범위, 소요는 합.
	s2 := &model.ASActionSet{ASID: as.ASID, Seq: 2, State: "final", WorkDate: "2026-12-01", StartTime: "17:00", DurationMin: 30}
	if err := sets.Upsert(s2); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	if _, st, en, dur := row(as.ASID); st != "15:00" || en != "17:30" || dur != 120 || segs(as.ASID) != 2 {
		t.Fatalf("다중 조치: %s~%s %d분 segs=%d", st, en, dur, segs(as.ASID))
	}
	// 겹치는 다른 업무가 있어도 막지 않는다(#9): 같은 담당자의 같은 시간대 업무를 만든 뒤 다시 반영.
	other := &model.WorkTask{WorkType: model.WBWorkAdmin, Title: "겹침", WorkDate: "2026-12-01", DueDate: "2026-12-01",
		StartTime: "15:00", EndTime: "16:00", Assignee: "송은호", Status: model.WBTaskWaiting, Priority: model.WBPriorityNormal}
	if err := wb.CreateTask(other); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatalf("겹침이 있어도 저장은 막히지 않아야 한다: %v", err)
	}
	// 일일 정리(SyncASDailyTask)는 일정표에서 옮긴 시각을 되돌리지 않는다.
	if _, err := db.Exec(`UPDATE work_tasks SET start_time='09:00', end_time='11:30' WHERE source_id=? AND source_role=''`, as.ASID); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTask(as); err != nil {
		t.Fatal(err)
	}
	if _, st, _, _ := row(as.ASID); st != "09:00" {
		t.Fatalf("일일 정리가 옮긴 시각을 되돌렸다: %s", st)
	}
	// 시각이 비어 있으면 일일 정리가 채운다(과거 건 보정).
	if _, err := db.Exec(`UPDATE work_tasks SET start_time='', end_time='' WHERE source_id=? AND source_role=''`, as.ASID); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTask(as); err != nil {
		t.Fatal(err)
	}
	if _, st, _, _ := row(as.ASID); st != "15:00" {
		t.Fatalf("시각이 빈 업무를 채우지 못했다: %q", st)
	}
}
