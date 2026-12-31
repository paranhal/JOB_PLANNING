package handler

import (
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

func (h *MaintenanceHandler) manageErrRedirect(c echo.Context, planID, msg string) error {
	return c.Redirect(http.StatusSeeOther, "/maintenance/"+planID+"/manage?err="+url.QueryEscape(msg))
}

func (h *MaintenanceHandler) manageYearPlanErr(c echo.Context, planID, msg string, year int, title string) error {
	q := url.Values{}
	q.Set("err", msg)
	q.Set("open_next", "1")
	if year > 0 {
		q.Set("np_year", strconv.Itoa(year))
	}
	if strings.TrimSpace(title) != "" {
		q.Set("np_title", title)
	}
	return c.Redirect(http.StatusSeeOther, "/maintenance/"+planID+"/manage?"+q.Encode())
}

func planYearOutOfRange(year int) string {
	now := time.Now().Year()
	if year < 2000 || year > now+5 {
		return "연도 범위를 확인하세요"
	}
	return ""
}

func (h *MaintenanceHandler) manageOKRedirect(c echo.Context, planID, msg string) error {
	return c.Redirect(http.StatusSeeOther, "/maintenance/"+planID+"/manage?ok="+url.QueryEscape(msg))
}

func parseVisitFilter(c echo.Context) repository.VisitFilter {
	month, _ := strconv.Atoi(firstNonEmpty(c.FormValue("month"), c.QueryParam("month")))
	return repository.VisitFilter{
		Month:   month,
		Region:  strings.TrimSpace(firstNonEmpty(c.FormValue("region"), c.QueryParam("region"))),
		Product: strings.TrimSpace(firstNonEmpty(c.FormValue("product_type"), c.QueryParam("product_type"))),
	}
}

// ManagePlan 정기점검 관리 화면 (§23.10).
func (h *MaintenanceHandler) ManagePlan(c echo.Context) error {
	prof := mntProfFrom(c)
	if !canViewMaintenance(c) {
		return echo.ErrForbidden
	}
	plan, err := h.requireVisiblePlan(c, c.Param("id"))
	if err != nil {
		return err
	}
	plans, err := h.repo.ListPlansWithCountsInOrg(currentOrg(c))
	if err != nil {
		return err
	}
	cfgs, _ := h.repo.ListSiteConfigs()
	cfgs = repository.FilterSiteConfigsByOrg(cfgs, plan.OrgID)
	regions := distinctRegions(cfgs)

	um, _ := strconv.Atoi(c.QueryParam("um"))
	if um < 1 || um > 12 {
		if plan.PlanYear == time.Now().Year() {
			um = int(time.Now().Month())
		} else {
			um = 1
		}
	}
	unassigned, _ := h.repo.ListOpenUnassignedSlotsFrom(plan.PlanID, plan.PlanYear, um, cfgs, nil)
	unassigned = repository.FilterSlotsBySiteConfigs(unassigned, cfgs)
	unassignedGroups := groupUnassignedByRegion(unassigned, cfgs)
	dupCount, _ := h.repo.CountDuplicateDrops(plan.PlanID, plan.PlanYear, 0)
	prof.mark("manage_load")

	var assignees []model.User
	if h.userRepo != nil {
		assignees = listAssignableForPicker(h.userRepo, c)
	}

	mismatch, err := h.repo.ListYearMismatchVisits(plan.OrgID) // 95-285
	if err != nil {
		return err
	}
	prof.mark("prepare")
	data := map[string]interface{}{
		"Title": fmt.Sprintf("정기점검 관리 %d년", plan.PlanYear), "Active": NavMaintenance,
		"Plan": plan, "Plans": plans, "IsAdmin": isAdminRole(c),
		"YearMismatch": mismatch,
		"Regions":      regions, "Assignees": assignees,
		"Unassigned": unassigned, "UnassignedGroups": unassignedGroups, "UnassignedMonth": um,
		"DupCount": dupCount,
		"FlashOK":  c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
		"OpenNext":       c.QueryParam("open_next") == "1",
		"NextYearInput":  firstNonEmpty(c.QueryParam("np_year"), strconv.Itoa(time.Now().Year()+1)),
		"NextTitleInput": firstNonEmpty(c.QueryParam("np_title"), strconv.Itoa(time.Now().Year()+1)+"년 정기점검"),
		"FilterMonth":    c.QueryParam("month"), "FilterRegion": c.QueryParam("region"),
		"FilterProduct":       c.QueryParam("product_type"),
		"NewYear":             time.Now().Year() + 1,
		"MaxPlanYear":         time.Now().Year() + 5,
		"HolidayMissing":      holidayMissingBanner(h.holidayRepo, plan.PlanYear),
		"OrgProducts":         h.orgProductList(plan.OrgID),
		"UseOrgProductLegend": h.useOrgProductLegend(plan.OrgID),
		"CanEdit":             canEditMaintenanceSchedule(c),
	}
	h.bulkDeleteView(c, plan, data)
	return c.Render(http.StatusOK, "maintenance/plan_manage.html", attachViewGroup(c, data))
}

func distinctRegions(cfgs []model.MaintenanceSiteConfig) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range cfgs {
		r := strings.TrimSpace(c.Region)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out
}

func (h *MaintenanceHandler) SetPlanStatus(c echo.Context) error {
	id := c.Param("id")
	if _, err := h.requireVisiblePlan(c, id); err != nil {
		return err
	}
	status := strings.TrimSpace(c.FormValue("status"))
	if err := h.repo.SetPlanStatus(id, status); err != nil {
		return h.manageErrRedirect(c, id, err.Error())
	}
	label := map[string]string{"draft": "초안", "approved": "승인", "archived": "보관"}[status]
	if label == "" {
		label = status
	}
	return h.manageOKRedirect(c, id, "상태를 "+label+"으로 바꿨습니다")
}

func (h *MaintenanceHandler) BulkUpdateAssignees(c echo.Context) error {
	id := c.Param("id")
	plan, err := h.requireVisiblePlan(c, id)
	if err != nil {
		return err
	}
	assignee := c.FormValue("assignee")
	if h.foreignAssignee(c, assignee, "") { // 95-215 규칙 O
		return h.manageErrRedirect(c, id, errAssigneeSameOrg)
	}
	filt := parseVisitFilter(c)
	n, err := h.repo.BulkUpdateAssignees(id, plan.PlanYear, filt, assignee)
	if err != nil {
		return h.manageErrRedirect(c, id, err.Error())
	}
	if n > 0 {
		if list, err := h.repo.ListVisitsFiltered(id, plan.PlanYear, filt); err == nil {
			for _, v := range list {
				h.recordVisitAssign(c, v.VisitID, v.Assignee, "", "", "", "")
			}
		}
	}
	return h.manageOKRedirect(c, id, fmt.Sprintf("담당자를 %d건 바꿨습니다", n))
}

func (h *MaintenanceHandler) AssignUnassignedSlots(c echo.Context) error {
	if !canEditMaintenanceSchedule(c) {
		return echo.ErrForbidden
	}
	plan, err := h.requireVisiblePlan(c, c.Param("id"))
	if err != nil {
		return err
	}
	id := plan.PlanID
	_ = c.Request().ParseForm()
	custs := c.Request().PostForm["customer_id"]
	products := c.Request().PostForm["product_type"]
	dates := c.Request().PostForm["visit_date"]
	assignee := strings.TrimSpace(c.FormValue("assignee"))
	project := strings.TrimSpace(c.FormValue("project_id"))
	cfgs, _ := h.repo.ListSiteConfigs()
	allow := map[string]bool{}
	for _, cfg := range repository.FilterSiteConfigsByOrg(cfgs, plan.OrgID) {
		allow[cfg.CustomerID] = true
	}
	n, skipped := 0, 0
	for i := range custs {
		date := ""
		if i < len(dates) {
			date = strings.TrimSpace(dates[i])
		}
		cid, unitProject := model.SplitUnit(custs[i]) // 95-294
		if date == "" || cid == "" {
			continue
		}
		if !allow[cid] {
			skipped++
			continue
		}
		product := ""
		if i < len(products) {
			product = products[i]
		}
		v := model.MaintenanceVisit{
			PlanID: id, VisitDate: date, CustomerID: cid,
			ProductType: product, Assignee: assignee, ProjectID: firstNonEmpty(unitProject, project), EntryCategory: "normal",
		}
		if err := applyVisitDupForm(c, &v); err != nil {
			return h.manageErrRedirect(c, id, err.Error())
		}
		if err := h.repo.AssignSlot(v); err != nil {
			return h.manageErrRedirect(c, id, err.Error())
		}
		n++
	}
	if h.wbRepo != nil && n > 0 {
		_, _ = h.wbRepo.EnsureMaintenanceTasks()
	}
	if n > 0 {
		h.repo.TouchPlanUpdated(id)
	}
	msg := fmt.Sprintf("미배정 %d건에 방문일을 넣었습니다", n)
	if skipped > 0 {
		msg += fmt.Sprintf(" · 다른 조직 %d건 건너뜀", skipped)
	}
	return h.manageOKRedirect(c, id, msg)
}
