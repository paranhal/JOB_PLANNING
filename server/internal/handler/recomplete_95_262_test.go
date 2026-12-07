package handler

import (
	"net/url"
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #4 회귀: 완료 → 진행중 → 재완료해도 완료일이 오늘로 바뀌지 않고, 마감일(지연일수 기준)도 그대로다.
func Test95_262_RecompleteKeepsCompleteDate(t *testing.T) {
	e, db, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "r262.db"))
	ck := jwtCookieUser(t, me)
	mustCreateBoardTask(t, repo, "재완료", "2026-12-01", "09:00", "10:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	tk := taskByTitle(t, repo, "재완료")
	post := func(status, progress string) {
		f := url.Values{"title": {"재완료"}, "work_type": {"admin"}, "work_date": {"2026-12-01"}, "due_date": {"2026-12-01"},
			"start_time": {"09:00"}, "end_time": {"10:00"}, "assignee": {me.FullName}, "status": {status}, "progress": {progress},
			"complete_note": {"처리"}, "priority": {"normal"}}
		postFormWith(t, e, "/workboard/tasks/"+tk.TaskID+"/update", f, ck, "application/json", "")
	}
	post("complete", "100")
	// 12/02에 완료했던 것으로 맞춘다(이후 날짜에 재완료하는 상황).
	if _, err := db.Exec(`UPDATE work_tasks SET complete_date='2026-12-02' WHERE task_id=?`, tk.TaskID); err != nil {
		t.Fatal(err)
	}
	post("in_progress", "50")
	post("complete", "100")
	var cd, due string
	_ = db.QueryRow(`SELECT COALESCE(complete_date,''), COALESCE(due_date,'') FROM work_tasks WHERE task_id=?`, tk.TaskID).Scan(&cd, &due)
	t.Logf("재완료 후 complete_date=%s due_date=%s", cd, due)
	if cd != "2026-12-02" {
		t.Errorf("재완료 완료일 %q, want 2026-12-02(보존)", cd)
	}
	if due != "2026-12-01" {
		t.Errorf("마감일이 바뀜: %q", due)
	}
}
