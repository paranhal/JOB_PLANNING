package handler

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-264: 영업 「수행 구조」. 쓰기 권한은 영업 건 CanWrite(canWriteSales) 와 같다. 새 권한 키·adminOnly 를 쓰지 않는다.

const salesPlanAnchor = "#sales-plan"

func salesPlanBack(id, key, msg string) string {
	q := "tab=plan"
	if key != "" {
		q += "&" + key + "=" + url.QueryEscape(msg)
	}
	return "/sales/" + id + "?" + q + salesPlanAnchor
}

// loadWritableSales 영업 건을 읽고 쓰기 권한·종료 여부를 확인한다. 종료된 영업 건의 구조는 읽기 전용.
func (h *SalesHandler) loadWritableSales(c echo.Context) (*model.SalesProject, error) {
	if h == nil || h.repo == nil || !canWriteSales(c) {
		return nil, echo.ErrForbidden
	}
	p, err := h.repo.Get(c.Param("id"))
	if err != nil || p == nil {
		return nil, echo.NewHTTPError(http.StatusNotFound, "영업 사업을 찾을 수 없습니다")
	}
	if p.Stage == model.SalesStage4Closed {
		return nil, echo.NewHTTPError(http.StatusForbidden, "종료된 영업 건의 수행 구조는 수정할 수 없습니다")
	}
	return p, nil
}

func (h *SalesHandler) planLog(c echo.Context, action string, id, detail string) {
	accessLog(c, auditlog.Record{Action: action, Result: auditlog.ResultOK,
		TargetTable: "sales_phases", SubjectName: id, Detail: detail})
}

func todayStr() string { return time.Now().Format("2006-01-02") }

func formWeight(c echo.Context) int {
	n, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("weight")))
	return n
}

// assigneeAllowed 담당자는 영업 담당자 선택과 같은 조직 범위 목록에서만 고른다(95-215).
func (h *SalesHandler) assigneeAllowed(c echo.Context, uid, current string) bool {
	uid = strings.TrimSpace(uid)
	if uid == "" || uid == strings.TrimSpace(current) {
		return true
	}
	for _, u := range listAssignableForPicker(h.userRepo, c) {
		if u.UserID == uid {
			return true
		}
	}
	return false
}

func (h *SalesHandler) PhaseCreate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	id, err := h.repo.CreateSalesPhase(p.SalesID, c.FormValue("name"), c.FormValue("plan_start"), c.FormValue("plan_end"), c.FormValue("note"), formWeight(c), ctxString(c, "user_name"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionCreate, p.SalesID, "수행 구조 단계 추가 "+id)
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "phase"))
}

func (h *SalesHandler) PhaseUpdate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.UpdateSalesPhase(p.SalesID, c.Param("pid"), c.FormValue("name"), c.FormValue("plan_start"), c.FormValue("plan_end"), c.FormValue("note"), formWeight(c)); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 단계 수정 "+c.Param("pid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "saved"))
}

func (h *SalesHandler) PhaseDelete(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.DeleteSalesPhase(p.SalesID, c.Param("pid")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionDelete, p.SalesID, "수행 구조 단계 삭제 "+c.Param("pid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "deleted"))
}

func (h *SalesHandler) PhaseMove(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.MoveSalesPhase(p.SalesID, c.Param("pid"), c.FormValue("dir")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "", ""))
}

func (h *SalesHandler) PhaseCopy(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	id, err := h.repo.CopySalesPhase(p.SalesID, c.Param("pid"), ctxString(c, "user_name"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionCreate, p.SalesID, "수행 구조 단계 복사 "+c.Param("pid")+" → "+id)
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "copied"))
}

type packageFormValues = repository.SalesPackageForm

func (h *SalesHandler) packageForm(c echo.Context, p *model.SalesProject, current string) (f packageFormValues, err error) {
	f.Name, f.DueDate = c.FormValue("name"), c.FormValue("due_date")
	f.TrackMode, f.NextNote = c.FormValue("track_mode"), c.FormValue("next_note")
	f.Weight = formWeight(c)
	f.AssigneeUID = strings.TrimSpace(c.FormValue("assignee_uid"))
	if f.AssigneeUID == "" {
		f.AssigneeUID = strings.TrimSpace(current)
		if f.AssigneeUID == "" {
			f.AssigneeUID = strings.TrimSpace(p.SalesOwnerID) // 기본값 = 영업 담당자
		}
	}
	if !h.assigneeAllowed(c, f.AssigneeUID, current) {
		return f, echo.NewHTTPError(http.StatusBadRequest, "선택할 수 없는 담당자입니다")
	}
	return f, nil
}

func (h *SalesHandler) PackageCreate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	f, err := h.packageForm(c, p, "")
	if err != nil {
		return err
	}
	id, err := h.repo.CreateSalesPackage(p.SalesID, c.FormValue("phase_id"), f, ctxString(c, "user_name"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionCreate, p.SalesID, "수행 구조 하부 업무 추가 "+id)
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "package"))
}

func (h *SalesHandler) PackageUpdate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	cur := ""
	if k, e := h.repo.SalesPackageByID(p.SalesID, c.Param("kid")); e == nil {
		cur = k.AssigneeUID
	}
	f, err := h.packageForm(c, p, cur)
	if err != nil {
		return err
	}
	if err := h.repo.UpdateSalesPackage(p.SalesID, c.Param("kid"), f); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 하부 업무 수정 "+c.Param("kid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "saved"))
}

func (h *SalesHandler) PackageDelete(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.DeleteSalesPackage(p.SalesID, c.Param("kid")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionDelete, p.SalesID, "수행 구조 하부 업무 삭제 "+c.Param("kid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "deleted"))
}

func (h *SalesHandler) PackageMove(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.MoveSalesPackage(p.SalesID, c.Param("kid"), c.FormValue("dir")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "", ""))
}

// PackageDone POST /sales/:id/packages/:kid/done — on=1(기본) 직접 완료, on=0 완료 취소.
func (h *SalesHandler) PackageDone(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	on := c.FormValue("on") != "0"
	if err := h.repo.SetSalesPackageDone(p.SalesID, c.Param("kid"), on, c.FormValue("done_date"), todayStr()); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 하부 업무 완료 처리 "+c.Param("kid")+" on="+strconv.FormatBool(on))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "", ""))
}

// PackageHold POST /sales/:id/packages/:kid/hold — on=1(기본) 보류, on=0 보류 해제.
func (h *SalesHandler) PackageHold(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	on := c.FormValue("on") != "0"
	if err := h.repo.SetSalesPackageHold(p.SalesID, c.Param("kid"), on); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 하부 업무 보류 "+c.Param("kid")+" on="+strconv.FormatBool(on))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "", ""))
}

// planLateShown 목록·카드에 보일 지연 건수. 종료된 영업 건은 지연 집계에서 뺀다.
func planLateShown(sm model.SalesStructureSummary, closed bool) int {
	if closed {
		return 0
	}
	return sm.LateCount
}

// ---- 작업 계획(3단계) ----

// planSiteIDsFromForm plan_site_ids(쉼표) + 반복 plan_site_id. 600곳 이상도 폼 항목 수 한도 없이 받는다.
func planSiteIDsFromForm(c echo.Context) []string {
	_ = c.Request().ParseForm()
	var out []string
	for _, v := range c.Request().Form["plan_site_ids"] {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
	}
	return append(out, c.Request().Form["plan_site_id"]...)
}

func (h *SalesHandler) PlanCreate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	id, err := h.repo.CreateSalesPlan(p.SalesID, c.Param("kid"), c.FormValue("name"), c.FormValue("due_date"), planSiteIDsFromForm(c))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionCreate, p.SalesID, "수행 구조 작업 계획 추가 "+id)
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "plan"))
}

func (h *SalesHandler) PlanUpdate(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.UpdateSalesPlan(p.SalesID, c.Param("plid"), c.FormValue("name"), c.FormValue("due_date")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 작업 계획 수정 "+c.Param("plid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "saved"))
}

func (h *SalesHandler) PlanSites(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.SetSalesPlanSites(p.SalesID, c.Param("plid"), planSiteIDsFromForm(c)); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionUpdate, p.SalesID, "수행 구조 작업 계획 대상 사이트 변경 "+c.Param("plid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "sites"))
}

func (h *SalesHandler) PlanDelete(c echo.Context) error {
	p, err := h.loadWritableSales(c)
	if err != nil {
		return err
	}
	if err := h.repo.DeleteSalesPlan(p.SalesID, c.Param("plid")); err != nil {
		return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_warn", err.Error()))
	}
	h.planLog(c, auditlog.ActionDelete, p.SalesID, "수행 구조 작업 계획 삭제 "+c.Param("plid"))
	return c.Redirect(http.StatusSeeOther, salesPlanBack(p.SalesID, "plan_ok", "deleted"))
}
