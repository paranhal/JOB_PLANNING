package handler

import (
	"net/url"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #3 정책 변경: 그룹을 지정한 업무는 구성원마다 자기 카드(업무)를 갖고, 완료는 각자 한다.
func Test95_262_GroupTaskPerMemberCards(t *testing.T) {
	e, repo, users, db := newProjectWorkHarness(t)
	g, tech, off := seedWorkGroupForBoard(t, db, users)

	rec := doForm(t, e, "/workboard/tasks", url.Values{
		"work_type": {"admin"}, "title": {"그룹 점검회의"}, "work_date": {"2026-12-08"},
		"start_time": {"09:00"}, "end_time": {"09:30"}, "assignee": {tech.FullName},
		"work_group_id": {g.GroupID}, "member_name": {off.FullName}, "redirect": {"/workboard/register"},
	})
	if rec.Code != 303 {
		t.Fatalf("등록 %d %s", rec.Code, rec.Body.String())
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_tasks WHERE title='그룹 점검회의'`).Scan(&n)
	if n != 2 {
		t.Fatalf("업무 %d건, want 2(대표+구성원)", n)
	}
	var offTask, mainTask string
	_ = db.QueryRow(`SELECT task_id FROM work_tasks WHERE title='그룹 점검회의' AND assignee=?`, off.FullName).Scan(&offTask)
	_ = db.QueryRow(`SELECT task_id FROM work_tasks WHERE title='그룹 점검회의' AND assignee=?`, tech.FullName).Scan(&mainTask)
	if offTask == "" || mainTask == "" {
		t.Fatalf("각자 업무 없음 main=%q off=%q", mainTask, offTask)
	}
	if gid := taskGroupID(t, db, offTask); gid != g.GroupID {
		t.Errorf("구성원 업무 그룹 %q", gid)
	}
	// 원 업무에는 같은 사람이 지원 참여자로 또 남지 않는다.
	var sup int
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_task_members WHERE task_id=? AND member_role='support'`, mainTask).Scan(&sup)
	if sup != 0 {
		t.Errorf("구성원이 원 업무 지원 참여자에도 남아 카드가 둘이 된다: %d", sup)
	}
	// 각자 완료: 구성원만 완료해도 대표 업무는 그대로다.
	if _, err := db.Exec(`UPDATE work_tasks SET status='complete', progress=100 WHERE task_id=?`, offTask); err != nil {
		t.Fatal(err)
	}
	// 원 업무를 고치면 완료 안 된 구성원 업무만 맞추고, 완료된 것은 건드리지 않는다.
	tk, _ := repo.GetTask(mainTask)
	tk.Title = "그룹 점검회의(수정)"
	if err := repo.UpdateTask(tk); err != nil {
		t.Fatal(err)
	}
	if err := repo.SyncGroupMemberTasks(tk); err != nil {
		t.Fatal(err)
	}
	var offTitle, mainStatus string
	_ = db.QueryRow(`SELECT title FROM work_tasks WHERE task_id=?`, offTask).Scan(&offTitle)
	_ = db.QueryRow(`SELECT status FROM work_tasks WHERE task_id=?`, mainTask).Scan(&mainStatus)
	if offTitle != "그룹 점검회의" {
		t.Errorf("완료된 구성원 업무가 바뀜: %q", offTitle)
	}
	if mainStatus == model.WBTaskComplete {
		t.Errorf("구성원 완료가 대표 업무까지 완료시킴")
	}
	// 대표 업무를 지우면 끝나지 않은 구성원 업무만 함께 지운다(완료 건은 이력).
	if err := repo.DeleteTask(mainTask); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM work_tasks WHERE task_id=?`, offTask).Scan(&n)
	if n != 1 {
		t.Errorf("완료된 구성원 업무는 남아야 한다: %d", n)
	}
}
