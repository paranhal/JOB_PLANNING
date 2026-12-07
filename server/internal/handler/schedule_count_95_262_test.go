package handler

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #2 재확인: 일정표 일 보기의 「접수(계획) N건」과 화면에 그려진 카드가 같은 업무를 센다.
// 시각 있음·시각 없음·기간 걸침·취소가 섞여도 건수와 카드가 어긋나지 않아야 한다.
func Test95_262_ScheduleCountMatchesCards(t *testing.T) {
	e, _, me, _, repo := seedPersonalBoard(t, "sqlite", filepath.Join(t.TempDir(), "c262.db"))
	ck := jwtCookieUser(t, me)
	day := "2026-12-03"
	for i, s := range [][2]string{{"09:00", "10:00"}, {"10:00", "11:00"}, {"11:00", "12:00"}} {
		mustCreateBoardTask(t, repo, "시각있음"+strconv.Itoa(i), day, s[0], s[1], model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	}
	mustCreateBoardTask(t, repo, "시각없음", day, "", "", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	mustCreateBoardTask(t, repo, "기간걸침", "2026-12-02", "13:00", "14:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskWaiting, model.WBWorkAdmin)
	span := taskByTitle(t, repo, "기간걸침")
	if _, err := repo.DB().Exec(`UPDATE work_tasks SET due_date=? WHERE task_id=?`, "2026-12-05", span.TaskID); err != nil {
		t.Fatal(err)
	}
	mustCreateBoardTask(t, repo, "취소됨", day, "15:00", "16:00", model.OrgIDLibrary, me.FullName, me.UserID, model.WBTaskCancelled, model.WBWorkAdmin)

	rec := doGetWith(t, e, "/workboard/board?view=day&date="+day, ck)
	if rec.Code != 200 {
		t.Fatalf("code=%d", rec.Code)
	}
	body := rec.Body.String()
	m := regexp.MustCompile(`접수\(계획\) (\d+)건`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("계획 건수 표시 없음")
	}
	n, _ := strconv.Atoi(m[1])
	shown := 0
	var missing []string
	for _, ti := range []string{"시각있음0", "시각있음1", "시각있음2", "시각없음", "기간걸침"} {
		if strings.Contains(body, ti) {
			shown++
		} else {
			missing = append(missing, ti)
		}
	}
	t.Logf("계획 건수=%d, 화면에 보이는 업무=%d, 안 보임=%v, 취소 표시=%v", n, shown, missing, strings.Contains(body, "취소됨"))
	if n != shown {
		t.Errorf("건수(%d)와 화면 카드(%d) 불일치, 안 보이는 업무: %v", n, shown, missing)
	}
}
