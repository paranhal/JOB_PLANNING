package repository

import (
	"customer-support/internal/appclock"
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #7·#8: AS 그룹 배정 시 그룹원 개인마다 업무가 생기고, 그룹 해제·탈퇴 때 정리된다.
func Test95_262_ASGroupMemberTasks(t *testing.T) {
	wb, asRepo := seed165Customer(t, filepath.Join(t.TempDir(), "a262.db"))
	db := wb.db
	for _, u := range [][3]string{{"U1", "김상현", "u1"}, {"U2", "박성준", "u2"}, {"U3", "박창훈", "u3"}} {
		if _, err := db.Exec(`INSERT INTO users(user_id,username,password_hash,full_name,role,is_active) VALUES(?,?,'x',?,'technician',1)`, u[0], u[2], u[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO work_groups(group_id,name,org_id,status,created_by) VALUES('WG1','현장팀','O01','active','U1')`); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"U1", "leader"}, {"U2", "member"}, {"U3", "member"}} {
		if _, err := db.Exec(`INSERT INTO work_group_members(group_id,user_id,role,joined_on,added_by) VALUES('WG1',?,?,'2026-01-01','U1')`, m[0], m[1]); err != nil {
			t.Fatal(err)
		}
	}
	as := &model.ASReceipt{
		CustomerID: "C1", ReceiptChannel: "phone", Requester: "홍", Symptom: "그룹",
		Urgency: "normal", Priority: "normal", AssignedTo: "김상현", AssignedUserID: "U1",
		ReceiptDatetime: appclock.Now(), Status: "assigned", VisitScheduledDate: "2026-12-10", WorkGroupID: "WG1",
	}
	if err := asRepo.Create(as); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTaskFromReceipt(as); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM work_tasks WHERE source_type='as' AND source_id=?`, as.ASID).Scan(&n)
		return n
	}
	if n := count(); n != 3 {
		t.Fatalf("그룹원 3명이면 업무 3건이어야 한다: %d", n)
	}
	for _, uid := range []string{"U2", "U3"} {
		var date, assignee string
		if err := db.QueryRow(`SELECT work_date, assignee FROM work_tasks WHERE source_type='as' AND source_id=? AND source_role=?`,
			as.ASID, "member:"+uid).Scan(&date, &assignee); err != nil || date != "2026-12-10" || assignee == "" {
			t.Fatalf("%s 업무: date=%q assignee=%q err=%v", uid, date, assignee, err)
		}
	}
	// 다시 저장해도 늘지 않는다.
	if err := wb.SyncASDailyTask(as); err != nil || count() != 3 {
		t.Fatalf("재동기화 후 건수 %d err=%v", count(), err)
	}
	// 예정일 변경이 그룹원 업무에 반영된다.
	as.VisitScheduledDate = "2026-12-11"
	if err := wb.SyncASDailyTask(as); err != nil {
		t.Fatal(err)
	}
	var d string
	_ = db.QueryRow(`SELECT work_date FROM work_tasks WHERE source_id=? AND source_role='member:U2'`, as.ASID).Scan(&d)
	if d != "2026-12-11" {
		t.Fatalf("예정일 미반영: %q", d)
	}
	// 그룹원 탈퇴 → 미완료 업무 삭제.
	if _, err := db.Exec(`UPDATE work_group_members SET left_on='2026-12-08' WHERE group_id='WG1' AND user_id='U3'`); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTask(as); err != nil || count() != 2 {
		t.Fatalf("탈퇴 후 건수 %d err=%v", count(), err)
	}
	// 그룹 해제 → 그룹원 업무 모두 삭제, 담당자 업무는 남음.
	as.WorkGroupID = ""
	if err := wb.SyncASDailyTask(as); err != nil || count() != 1 {
		t.Fatalf("그룹 해제 후 건수 %d err=%v", count(), err)
	}
	// 이미 완료된 접수는 일일 정리 때 그룹원 업무를 새로 만들지 않는다.
	done := &model.ASReceipt{
		CustomerID: "C1", ReceiptChannel: "phone", Requester: "홍", Symptom: "완료건",
		Urgency: "normal", Priority: "normal", AssignedTo: "김상현", AssignedUserID: "U1",
		ReceiptDatetime: appclock.Now(), Status: "completed", VisitScheduledDate: "2026-11-25", WorkGroupID: "WG1",
	}
	if err := asRepo.Create(done); err != nil {
		t.Fatal(err)
	}
	if err := wb.SyncASDailyTask(done); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_tasks WHERE source_type='as' AND source_id=?`, done.ASID).Scan(&n)
	if n != 1 {
		t.Fatalf("완료 접수는 담당자 업무 1건만: %d", n)
	}
}
