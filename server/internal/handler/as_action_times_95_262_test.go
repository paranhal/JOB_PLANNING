package handler

import (
	"net/http"
	"net/url"
	"testing"

	"customer-support/internal/model"
)

// 95-262 #11: 조치에서 정한 작업 날짜·시작·시간이 일정(업무)에 반영된다. 임시 저장도 마찬가지.
func Test95_262_ASActionTimeReachesSchedule(t *testing.T) {
	e, h, _, _, asID := newASActionFixture(t)
	form := url.Values{
		"seq": {"1"}, "s1_work_place": {"field"}, "s1_process_type": {"visit"},
		"s1_work_date": {"2026-11-03"}, "s1_start_time": {"13:00"}, "s1_duration_min": {"60"},
		"s1_action_taken": {"현장 점검 작업 시간 반영"}, "s1_result_code": {model.ResultDone},
		"s1_cause_cat1": {"server"}, "s1_cause_cat2": {"server.hw"}, "s1_leave_same": {"1"},
		"draft": {"1"},
	}
	rec := postASActionSet(t, e, asID, form)
	if rec.Code != http.StatusOK {
		t.Fatalf("임시 저장 %d %s", rec.Code, rec.Body.String())
	}
	tk, err := h.AS.wbRepo.GetTaskBySource(model.WBSourceAS, asID)
	if err != nil || tk == nil {
		t.Fatalf("AS 일일업무 없음: %v", err)
	}
	t.Logf("일정: %s %s~%s %d분", tk.WorkDate, tk.StartTime, tk.EndTime, tk.DurationMin)
	if tk.WorkDate != "2026-11-03" || tk.StartTime != "13:00" || tk.EndTime != "14:00" || tk.DurationMin != 60 {
		t.Errorf("조치 시각이 일정에 반영되지 않음: %s %s~%s %d분", tk.WorkDate, tk.StartTime, tk.EndTime, tk.DurationMin)
	}
}
