package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-285: 방문의 계획 연도 = 방문 날짜 연도.

// planForVisitDate 저장할 계획 ID. 다음 해 계획이 없으면 사람이 확인(create_plan=1)하고
// 관리자일 때만 만든다. 자동으로 만들지 않는다.
func (h *MaintenanceHandler) planForVisitDate(c echo.Context, planID, date string) (string, error) {
	target, err := h.repo.PlanIDForVisitDate(planID, date)
	var missing repository.PlanMissingError
	if errors.As(err, &missing) && c.FormValue("create_plan") == "1" && isAdminRole(c) && canEditMaintenanceSchedule(c) {
		p, cerr := h.repo.CreatePlanForOrg(missing.OrgID, missing.Year, fmt.Sprintf("%d년 정기점검", missing.Year))
		if cerr != nil {
			return "", cerr
		}
		return p.PlanID, nil
	}
	return target, err
}

// planDayURL 계획이 바뀐 저장 뒤에는 옮겨 간 계획의 그 날짜를 보여 준다.
func planDayURL(planID, date, ok string) string {
	month := 1
	if len(date) >= 7 {
		month, _ = strconv.Atoi(date[5:7])
	}
	q := url.Values{"view": {"calendar"}, "month": {strconv.Itoa(month)}, "day": {date}}
	if ok != "" {
		q.Set("ok", ok)
	}
	return "/maintenance/" + planID + "?" + q.Encode()
}

// ensureMntPlan 올해 날짜는 종전대로 계획을 보장하고, 다른 연도는 있는 계획만 쓴다.
func ensureMntPlan(repo *repository.MaintenanceRepo, orgID, date string) (*model.MaintenancePlan, error) {
	year := repository.VisitDateYear(date)
	if year == 0 || year == time.Now().Year() {
		return repo.EnsureYearPlan(orgID, time.Now().Year())
	}
	return repo.ResolvePlanForDate(orgID, date)
}

// guardMntVisitYear 업무 화면에서 날짜를 옮기기 전에, 연결된 방문이 따라갈 수 있는지 먼저 본다.
func (h *WorkboardHandler) guardMntVisitYear(kind, refID, date string) error {
	if h == nil || h.mntRepo == nil || strings.TrimSpace(date) == "" {
		return nil
	}
	if kind != model.WBWorkMaintenance && kind != model.WBSourceMaintenance {
		if kind != "task" || h.repo == nil {
			return nil
		}
		t, err := h.repo.GetTask(refID)
		if err != nil || t == nil || t.SourceType != model.WBSourceMaintenance {
			return nil
		}
		refID = t.SourceID
	}
	v, err := h.mntRepo.GetVisit(refID)
	if err != nil || v == nil || v.VisitDate == date {
		return nil
	}
	target, err := h.mntRepo.PlanIDForVisitDate(v.PlanID, date)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	if target != v.PlanID && v.Completed {
		return echo.NewHTTPError(http.StatusBadRequest, repository.ErrCompletedYearMove.Error())
	}
	return nil
}

// MntNavLink 달력 앞뒤 이동. 연도를 넘으면 인접 계획, 계획이 없으면 만들기 링크.
type MntNavLink struct {
	Href    string
	Create  bool
	Year    int
	Blocked bool // 계획이 없고 만들 권한도 없다
}

func (h *MaintenanceHandler) mntNavLink(c echo.Context, plan *model.MaintenancePlan, month, step int, extra string) MntNavLink {
	year, m := plan.PlanYear, month+step
	if m < 1 {
		year, m = year-1, 12
	} else if m > 12 {
		year, m = year+1, 1
	}
	id := plan.PlanID
	if year != plan.PlanYear {
		p, err := h.repo.ResolvePlanForDate(plan.OrgID, fmt.Sprintf("%04d-%02d-01", year, m))
		if err != nil || p == nil {
			if isAdminRole(c) {
				return MntNavLink{Href: "/maintenance/new?year=" + strconv.Itoa(year), Create: true, Year: year}
			}
			return MntNavLink{Blocked: true, Year: year}
		}
		id = p.PlanID
	}
	return MntNavLink{Href: "/maintenance/" + id + "?view=calendar&month=" + strconv.Itoa(m) + extra, Year: year}
}

// attachAdjacentYearChips 달력의 다른 연도 칸에 그 연도 계획 방문을 읽기 전용으로 넣는다.
func (h *MaintenanceHandler) attachAdjacentYearChips(weeks [][]MntCalDay, plan *model.MaintenancePlan, extra string, filter func([]model.MaintenanceVisit) []model.MaintenanceVisit) {
	byYear := map[int]map[string][]model.MaintenanceVisit{}
	planByYear := map[int]string{}
	for wi := range weeks {
		for di := range weeks[wi] {
			cell := &weeks[wi][di]
			if !cell.OtherYear {
				continue
			}
			days, ok := byYear[cell.Year]
			if !ok {
				days = map[string][]model.MaintenanceVisit{}
				byYear[cell.Year] = days
				if p, err := h.repo.ResolvePlanForDate(plan.OrgID, cell.Date); err == nil && p != nil {
					planByYear[cell.Year] = p.PlanID
					if list, err := h.repo.ListVisits(p.PlanID); err == nil {
						for _, v := range filter(model.DatedVisits(list)) {
							days[mntVisitPlanDate(v)] = append(days[mntVisitPlanDate(v)], v)
						}
					}
				}
			}
			if planByYear[cell.Year] != "" {
				cell.OtherHref = "/maintenance/" + planByYear[cell.Year] + "?view=calendar&month=" + strconv.Itoa(cell.Month) + "&day=" + cell.Date + extra
			}
			for _, v := range days[cell.Date] {
				cell.OtherChips = append(cell.OtherChips, MntOtherChip{
					Label: visitLabel(v),
					Title: fmt.Sprintf("%d년 계획 · %s (읽기 전용)", cell.Year, visitLabel(v)),
					Href:  cell.OtherHref,
				})
			}
		}
	}
}

// MntOtherChip 인접 연도 방문 칩.
type MntOtherChip struct{ Label, Title, Href string }

// MoveYearMismatch 연도 불일치 방문을 사람이 고른 것만 날짜 연도 계획으로 옮긴다.
func (h *MaintenanceHandler) MoveYearMismatch(c echo.Context) error {
	if !canEditMaintenanceSchedule(c) {
		return echo.ErrForbidden
	}
	plan, err := h.requireVisiblePlan(c, c.Param("id"))
	if err != nil {
		return err
	}
	_ = c.Request().ParseForm()
	listed, err := h.repo.ListYearMismatchVisits(plan.OrgID)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, x := range listed {
		allowed[x.VisitID] = true
	}
	moved, fails := 0, []string{}
	for _, id := range c.Request().PostForm["visit_id"] {
		if !allowed[id] { // 다른 조직 방문이거나 이미 맞는 건
			continue
		}
		if h.visitHasOpenLive(id) {
			fails = append(fails, "작업 중인 방문은 옮길 수 없습니다")
			continue
		}
		if err := h.repo.RealignVisitPlan(id); err != nil {
			fails = append(fails, err.Error())
			continue
		}
		moved++
	}
	msg := fmt.Sprintf("연도 불일치 방문 %d건을 옮겼습니다", moved)
	if len(fails) > 0 {
		return h.manageErrRedirect(c, plan.PlanID, fmt.Sprintf("%s · 제외 %d건: %s", msg, len(fails), fails[0]))
	}
	return h.manageOKRedirect(c, plan.PlanID, msg)
}
