package handler

import (
	"customer-support/internal/appclock"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func multiDayEnv262(t *testing.T) env226 {
	e := setup226(t)
	g := e.e.Group("")
	g.Use(e.h.Auth.AuthMiddleware)
	g.POST("/workboard/tasks/:id/update", e.h.Workboard.UpdateTask)
	g.POST("/workboard/board/kanban-move", e.h.Workboard.BoardKanbanMove)
	return e
}

// 95-262 #5: 3일 업무(오늘~모레)를 당일에 완료할 때 이후 일정이 함께 완료되지 않는다.
func TestMultiDayCompletePaths95_262(t *testing.T) {
	today := appclock.Now().Format("2006-01-02")
	last := appclock.Now().AddDate(0, 0, 2).Format("2006-01-02")
	mk := func() env226 {
		e := multiDayEnv262(t)
		e.exec(`UPDATE work_tasks SET status='in_progress', work_date=?, due_date=?, assignee=?, assignee_user_id=? WHERE task_id='TD'`,
			today, last, e.oa.FullName, e.oa.UserID)
		return e
	}
	upd := func(e env226, extra url.Values) *httptest.ResponseRecorder {
		f := url.Values{"title": {"3일 업무"}, "work_type": {"admin"}, "status": {"complete"}, "complete_note": {"당일 작업 끝"},
			"progress": {"100"}, "priority": {"normal"}}
		for k, v := range extra {
			f[k] = v
		}
		return e.do("POST", "/workboard/tasks/TD/update", f, e.oa)
	}
	kan := func(e env226, extra url.Values) *httptest.ResponseRecorder {
		f := url.Values{"item_key": {"task:TD"}, "from": {kanbanColProgress}, "to": {kanbanColDone}, "complete_note": {"끝"}, "date": {today}}
		for k, v := range extra {
			f[k] = v
		}
		return e.do("POST", "/workboard/board/kanban-move", f, e.oa)
	}
	status := func(e env226) string { return e.scalar(`SELECT status FROM work_tasks WHERE task_id='TD'`) }

	for name, run := range map[string]func(env226, url.Values) *httptest.ResponseRecorder{"update": upd, "kanban": kan} {
		// 선택 없이는 완료되지 않고 선택 안내로 간다.
		e := mk()
		r := run(e, nil)
		if status(e) == "complete" || !strings.Contains(loc(r), "multi_day_choice") {
			t.Fatalf("%s: 선택 없이 완료됨 status=%s loc=%s", name, status(e), loc(r))
		}
		page := e.do("GET", "/workboard/tasks/TD?err=multi_day_choice", nil, e.oa).Body.String()
		if !strings.Contains(page, "오늘까지만 완료") {
			t.Fatalf("%s: 선택 안내 문구 없음", name)
		}
		// 오늘까지만: 업무는 계속 진행, 오늘 일정만 완료.
		e = mk()
		run(e, url.Values{"complete_scope": {"today"}})
		if status(e) == "complete" || e.scalar(`SELECT COUNT(*) FROM work_task_day_progress WHERE task_id='TD' AND done_pct>=100`) != "1" {
			t.Fatalf("%s: 오늘까지만 처리 status=%s", name, status(e))
		}
		// 전체 완료: 이후 일정 제외, 종료일이 오늘로 줄고 업무 완료.
		e = mk()
		run(e, url.Values{"complete_scope": {"all"}})
		if status(e) != "complete" || e.scalar(`SELECT due_date FROM work_tasks WHERE task_id='TD'`) != today {
			t.Fatalf("%s: 전체 완료 status=%s due=%s", name, status(e), e.scalar(`SELECT due_date FROM work_tasks WHERE task_id='TD'`))
		}
	}
	// 마지막 날에 완료하면 선택 없이 완료된다.
	e := mk()
	e.exec(`UPDATE work_tasks SET work_date=?, due_date=? WHERE task_id='TD'`, appclock.Now().AddDate(0, 0, -2).Format("2006-01-02"), today)
	upd(e, nil)
	if status(e) != "complete" {
		t.Fatalf("마지막 날 완료 status=%s", status(e))
	}
}

// 95-262 #6: 「오늘까지만 완료」로 일부 날짜만 끝낸 여러 날 업무는 일정표에 「부분완료 n/N일」 칩이 보이고, 업무 상태는 그대로다.
func TestMultiDayPartialChipOnSchedule95_262(t *testing.T) {
	today := appclock.Now().Format("2006-01-02")
	last := appclock.Now().AddDate(0, 0, 2).Format("2006-01-02")
	e := multiDayEnv262(t)
	e.exec(`UPDATE work_tasks SET status='in_progress', work_date=?, due_date=?, assignee=?, assignee_user_id=? WHERE task_id='TD'`,
		today, last, e.oa.FullName, e.oa.UserID)
	view := func() string {
		return e.do("GET", "/workboard/board?view=sched&range=day&date="+today+"&auto=0", nil, e.oa).Body.String()
	}
	if strings.Contains(view(), "data-partial-days") {
		t.Fatal("일자별 완료가 없는데 부분완료 칩이 보인다")
	}
	if r := e.do("POST", "/workboard/tasks/TD/complete-multi", url.Values{"mode": {"today"}, "date": {today}}, e.oa); strings.Contains(loc(r), "err=") {
		t.Fatalf("오늘까지만 완료 %s", loc(r))
	}
	body := view()
	if !strings.Contains(body, "부분완료 1/3일") {
		t.Fatalf("일정표에 부분완료 칩이 없다")
	}
	if got := e.scalar(`SELECT status FROM work_tasks WHERE task_id='TD'`); got == "complete" {
		t.Fatalf("업무 전체가 완료됨: %s", got)
	}
	// 업무 전체를 완료하면 칩은 사라지고 「완료」로 보인다.
	e.exec(`UPDATE work_tasks SET status='complete', complete_date=? WHERE task_id='TD'`, today)
	if strings.Contains(view(), "data-partial-days") {
		t.Fatal("완료 업무에 부분완료 칩이 남아 있다")
	}
}
