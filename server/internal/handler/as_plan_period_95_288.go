package handler

import (
	"strings"

	"customer-support/internal/model"

	"github.com/labstack/echo/v4"
)

// parseASPlanPeriod 95-288: AS 조치 화면의 업무 기간. 하루면 종료일은 비운다(= 시작일).
// plan_present 가 없거나 시작일이 비면 아무것도 바꾸지 않는다("" 반환).
func parseASPlanPeriod(c echo.Context) (start, end, errCode string) {
	if c.FormValue("plan_present") != "1" {
		return "", "", ""
	}
	rawStart := strings.TrimSpace(c.FormValue("plan_start"))
	if rawStart == "" {
		return "", "", ""
	}
	start = normalizeVisitDate(rawStart)
	if start == "" || model.RequireAppDateYear(start) != nil {
		return "", "", "plan_date_year"
	}
	if strings.TrimSpace(c.FormValue("plan_mode")) != "multi" {
		return start, "", ""
	}
	rawEnd := strings.TrimSpace(c.FormValue("plan_end"))
	if rawEnd == "" {
		return "", "", "plan_end_required"
	}
	end = normalizeVisitDate(rawEnd)
	if end == "" || model.RequireAppDateYear(end) != nil {
		return "", "", "plan_date_year"
	}
	if end < start {
		return "", "", "plan_date_order"
	}
	if end == start {
		end = ""
	}
	return start, end, ""
}

// applyASPlanPeriod 시작일은 접수 예정일로, 종료일은 as_plan_period 에 저장한다. 시작일이 없으면 건드리지 않는다.
func (h *ASHandler) applyASPlanPeriod(as *model.ASReceipt, start, end string) {
	if h == nil || as == nil || start == "" {
		return
	}
	if strings.TrimSpace(as.VisitScheduledDate) != start && h.repo != nil {
		_ = h.repo.UpdateVisitScheduledDate(as.ASID, start, true)
		as.VisitScheduledDate = start
	}
	if h.wbRepo != nil {
		_ = h.wbRepo.SetASPlanEnd(as.ASID, end)
	}
}

// alignASDailyStart 일일업무의 시작일을 사용자가 고른 날로 맞춘다(동기화는 조치 구간이 있으면 시작일을 보존하므로).
func (h *ASHandler) alignASDailyStart(daily *model.WorkTask, start string) {
	if h == nil || h.wbRepo == nil || daily == nil || start == "" || daily.WorkDate == start {
		return
	}
	daily.WorkDate = start
	_ = h.wbRepo.UpdateTask(daily)
}

// ASPlanPeriodView 조치 화면 「업무 기간」 입력란의 초기값.
type ASPlanPeriodView struct {
	Start, End string
	Multi      bool
}

func asPlanPeriodView(as *model.ASReceipt, daily *model.WorkTask, today string) ASPlanPeriodView {
	v := ASPlanPeriodView{}
	if daily != nil {
		v.Start = strings.TrimSpace(daily.WorkDate)
		v.End = strings.TrimSpace(daily.DueDate)
	}
	if v.Start == "" && as != nil {
		v.Start = strings.TrimSpace(as.VisitScheduledDate)
	}
	if v.Start == "" {
		v.Start = today
	}
	if v.End > v.Start {
		v.Multi = true
	} else {
		v.End = ""
	}
	return v
}
