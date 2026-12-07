package handler

import (
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #9 재현: 같은 시간대 3건을 차례로 완료한다. 3번째가 막히는 경로를 확인한다.
func Test95_262_MultiCompleteSameSlot(t *testing.T) {
	e, _, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "m262.db"))
	ck := jwtCookieUser(t, me)
	day := "2026-12-03"
	titles := []string{"겹침A", "겹침B", "겹침C"}
	for _, ti := range titles {
		mustCreateBoardTask(t, repo, ti, day, "13:00", "14:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	}
	for i, ti := range titles {
		tk := taskByTitle(t, repo, ti)
		form := url.Values{
			"title": {ti}, "work_type": {"admin"}, "work_date": {day}, "due_date": {day},
			"start_time": {"13:00"}, "end_time": {"14:00"}, "assignee": {me.FullName},
			"status": {"complete"}, "progress": {"100"}, "complete_note": {"작업 완료"}, "priority": {"normal"},
		}
		rec := postFormWith(t, e, "/workboard/tasks/"+tk.TaskID+"/update", form, ck, "application/json", "")
		got := taskByTitle(t, repo, ti)
		t.Logf("%d번째 %s: code=%d status=%s loc=%q body=%.120s", i+1, ti, rec.Code, got.Status, rec.Header().Get("Location"), rec.Body.String())
		if got.Status != model.WBTaskComplete {
			t.Errorf("%d번째 완료 안 됨 (code=%d)", i+1, rec.Code)
		}
	}
	_ = http.StatusOK

	// 일정을 바꾸는 저장에서는 종전대로 겹침 안내(409)를 한다.
	for _, ti := range []string{"대기D", "대기E"} {
		mustCreateBoardTask(t, repo, ti, day, "17:00", "18:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	}
	tk := taskByTitle(t, repo, "대기E")
	rec := postFormWith(t, e, "/workboard/tasks/"+tk.TaskID+"/update", url.Values{
		"title": {"대기E"}, "work_type": {"admin"}, "work_date": {day}, "due_date": {day},
		"scope": {"register"}, "start_time": {"17:30"}, "end_time": {"18:30"}, "assignee": {me.FullName}, "priority": {"normal"},
	}, ck, "application/json", "")
	if rec.Code != http.StatusConflict {
		t.Errorf("일정 변경 저장은 겹침 안내(409)여야 한다: %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}
