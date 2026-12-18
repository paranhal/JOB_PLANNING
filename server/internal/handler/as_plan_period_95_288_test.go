package handler

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"customer-support/internal/model"
)

func planForm(extra url.Values) url.Values {
	form := url.Values{
		"status": {"in_progress"}, "work_place": {"field"}, "process_type": {"visit"}, "cause_type": {"hw"},
		"action_taken": {"기간 입력 확인"}, "time_spent": {"30"}, "work_date": {"2026-11-03"},
		"result_code": {model.ResultDone},
	}
	for k, v := range extra {
		form[k] = v
	}
	return form
}

// 95-288: 조치 화면에서 업무 시작일·종료일(하루/여러 날)을 넣으면 일일업무에 반영되고, 다음 동기화에도 유지된다.
func Test95_288_ASActionPlanPeriod(t *testing.T) {
	e, h, _, _, asID := newASActionFixture(t)
	rec := postASAction(t, e, asID, planForm(url.Values{
		"plan_present": {"1"}, "plan_mode": {"multi"}, "plan_start": {"2026-11-03"}, "plan_end": {"2026-11-06"},
	}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("저장 %d %s", rec.Code, rec.Body.String())
	}
	tk, _ := h.AS.wbRepo.GetTaskBySource(model.WBSourceAS, asID)
	if tk == nil || tk.WorkDate != "2026-11-03" || tk.DueDate != "2026-11-06" {
		t.Fatalf("여러 날 반영 실패: %+v", tk)
	}
	if got := h.AS.wbRepo.ASPlanEnd(asID); got != "2026-11-06" {
		t.Errorf("종료일 저장 %q", got)
	}
	// 동기화를 다시 돌려도 종료일이 예정일로 덮이지 않는다.
	h.AS.syncASPlannedDailyTask(asID)
	tk, _ = h.AS.wbRepo.GetTaskBySource(model.WBSourceAS, asID)
	if tk.DueDate != "2026-11-06" {
		t.Errorf("동기화 후 종료일 %q", tk.DueDate)
	}
	// 하루로 바꾸면 종료일 기록이 지워지고 종료일=시작일.
	rec = postASAction(t, e, asID, planForm(url.Values{
		"plan_present": {"1"}, "plan_mode": {"day"}, "plan_start": {"2026-11-04"},
	}))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("하루 저장 %d", rec.Code)
	}
	tk, _ = h.AS.wbRepo.GetTaskBySource(model.WBSourceAS, asID)
	if tk.WorkDate != "2026-11-04" || tk.DueDate != "2026-11-04" || h.AS.wbRepo.ASPlanEnd(asID) != "" {
		t.Errorf("하루 전환: %s~%s end=%q", tk.WorkDate, tk.DueDate, h.AS.wbRepo.ASPlanEnd(asID))
	}
}

func TestParseASPlanPeriodErrors(t *testing.T) {
	e, _, _, _, asID := newASActionFixture(t)
	for _, tc := range []struct {
		name string
		f    url.Values
		want string
	}{
		{"종료일 없음", url.Values{"plan_present": {"1"}, "plan_mode": {"multi"}, "plan_start": {"2026-11-03"}}, "plan_end_required"},
		{"종료일이 앞", url.Values{"plan_present": {"1"}, "plan_mode": {"multi"}, "plan_start": {"2026-11-03"}, "plan_end": {"2026-11-01"}}, "plan_date_order"},
	} {
		rec := postASAction(t, e, asID, planForm(tc.f))
		loc := rec.Header().Get("Location")
		if !strings.Contains(loc, "err="+tc.want) {
			t.Errorf("%s: %d loc=%q", tc.name, rec.Code, loc)
		}
	}
}
