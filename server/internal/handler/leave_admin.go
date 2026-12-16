package handler

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/leavecalc"
	"customer-support/internal/service/leaveledger"
)

func (h *LeaveHandler) canTeamView(c echo.Context) bool {
	if currentUserID(c) == "" {
		return false
	}
	if hasPerm(c, model.PermLeaveTeamView) || isAdminRole(c) {
		return true
	}
	return h.isOrgHead(h.actor(c))
}

func (h *LeaveHandler) canLeaveAdmin(c echo.Context) bool {
	return hasPerm(c, model.PermLeaveAdmin) || isAdminRole(c)
}

func (h *LeaveHandler) canLeaveAdminWrite(c echo.Context) bool {
	return h.canLeaveAdmin(c) && !isReadOnly(c) && !viewAsActive(c)
}

func (h *LeaveHandler) leaveScopeOrg(c echo.Context) string {
	role := currentRole(c)
	if role == model.RoleVisionAdmin || role == model.RoleCLevel {
		return ""
	}
	org := currentOrg(c)
	if org == repository.OrgAll {
		return ""
	}
	if hr := h.leaveHROrgID(); hr != "" && org == hr {
		return "" // 경영지원팀은 전 직원의 연차를 관리한다
	}
	return org
}

func (h *LeaveHandler) ledger() *leaveledger.Service {
	if h.svc != nil && h.svc.Ledger != nil {
		if h.svc.Now != nil {
			h.svc.Ledger.Now = h.svc.Now // 95-280: 예정/사용 구분이 서비스와 같은 시계를 쓴다
		}
		return h.svc.Ledger
	}
	return leaveledger.New(h.svc.DB)
}

func (h *LeaveHandler) Team(c echo.Context) error {
	if !h.canTeamView(c) {
		return echo.ErrForbidden
	}
	asOf := h.nowDate()
	rows, err := h.ledger().OrgMemberRows(h.leaveScopeOrg(c), asOf)
	if err != nil {
		return err
	}
	return c.Render(http.StatusOK, "leave/team.html", map[string]interface{}{
		"Title":    "팀 휴가",
		"Active":   NavLeavesTeam,
		"Rows":     rows,
		"ShowOrg":  h.leaveScopeOrg(c) == "",
		"CanAdmin": h.canLeaveAdmin(c),
	})
}

func (h *LeaveHandler) Admin(c echo.Context) error {
	if !h.canLeaveAdmin(c) {
		return echo.ErrForbidden
	}
	led := h.ledger()
	scope := h.leaveScopeOrg(c)
	month := strings.TrimSpace(c.QueryParam("month"))
	if len(month) < 7 {
		month = h.nowDate()
		if len(month) >= 7 {
			month = month[:7]
		}
	}
	asOf := h.nowDate()
	members, err := led.OrgMemberRows(scope, asOf)
	if err != nil {
		return err
	}
	unreg, nohire, err := led.GapRows(scope)
	if err != nil {
		return err
	}
	abs, err := led.AbsenceRows(scope, month)
	if err != nil {
		return err
	}
	settle, err := led.SettlementRows(scope, asOf)
	if err != nil {
		return err
	}
	histUser := strings.TrimSpace(c.QueryParam("user_id"))
	var hist []leaveledger.HistoryRow
	var corrs []leaveledger.CorrectionRow
	states := map[string]leaveledger.CorrectionState{} // 95-277: 수정 폼 초기값
	for _, m := range members {
		if st, err := led.CorrectionStateOf(m.UserID); err == nil {
			states[m.UserID] = st
		}
	}
	if histUser != "" {
		if _, err := h.scopedUserOrg(c, histUser); err != nil {
			return err
		}
		hist, _ = led.History(histUser)
		corrs, _ = led.Corrections(histUser)
	}
	return c.Render(http.StatusOK, "leave/admin.html", map[string]interface{}{
		"Title":    "휴가 관리",
		"Active":   NavLeaveAdmin,
		"Members":  members,
		"Unreg":    unreg,
		"NoHire":   nohire,
		"Absence":  abs,
		"Settle":   settle,
		"Hist":     hist,
		"Corrs":    corrs,
		"States":   states,
		"HistUser": histUser,
		"Month":    month,
		"ShowOrg":  scope == "",
		"CanWrite": h.canLeaveAdminWrite(c),
		"OK":       strings.TrimSpace(c.QueryParam("ok")),
		"Error":    strings.TrimSpace(c.QueryParam("err")),
	})
}

func (h *LeaveHandler) AbsenceXLSX(c echo.Context) error {
	if !h.canLeaveAdmin(c) {
		return echo.ErrForbidden
	}
	month := strings.TrimSpace(c.QueryParam("month"))
	rows, err := h.ledger().AbsenceRows(h.leaveScopeOrg(c), month)
	if err != nil {
		return err
	}
	xf := excelize.NewFile()
	sheet := xf.GetSheetName(0)
	_ = xf.SetSheetRow(sheet, "A1", &[]interface{}{"일시", "이름", "조직", "문서", "구분", "일수", "분", "비고"})
	for i, r := range rows {
		cell := fmt.Sprintf("A%d", i+2)
		_ = xf.SetSheetRow(sheet, cell, &[]interface{}{r.CreatedAt, r.Name, r.OrgID, r.LeaveReqID, r.Kind, r.DaysLabel, r.Minutes, r.Note})
	}
	buf, err := xf.WriteToBuffer()
	if err != nil {
		return err
	}
	name := "결근전환.xlsx"
	if len(month) >= 7 {
		name = "결근전환-" + month[:7] + ".xlsx"
	}
	c.Response().Header().Set(echo.HeaderContentDisposition, `attachment; filename="`+name+`"`)
	return c.Blob(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", buf.Bytes())
}

func (h *LeaveHandler) SetHire(c echo.Context) error {
	if !h.canLeaveAdminWrite(c) {
		return echo.ErrForbidden
	}
	userID := strings.TrimSpace(c.FormValue("user_id"))
	hire := strings.TrimSpace(c.FormValue("hire_date"))
	org, err := h.scopedUserOrg(c, userID)
	if err != nil {
		return err
	}
	if hire == "" {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?err="+url.QueryEscape("입사일을 입력하세요"))
	}
	if err := h.ledger().SetHireDate(userID, org, hire); err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?err="+url.QueryEscape(err.Error()))
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "employee_profiles", SubjectName: userID, Detail: "입사일"})
	return c.Redirect(http.StatusSeeOther, "/admin/leaves?ok="+url.QueryEscape("입사일을 저장했습니다.")+"&user_id="+url.QueryEscape(userID))
}

func (h *LeaveHandler) SetAuto(c echo.Context) error {
	if !h.canLeaveAdminWrite(c) {
		return echo.ErrForbidden
	}
	userID := strings.TrimSpace(c.FormValue("user_id"))
	on := c.FormValue("auto") == "1" || c.FormValue("auto") == "on"
	org, err := h.scopedUserOrg(c, userID)
	if err != nil {
		return err
	}
	led := h.ledger()
	if err := led.SetAutoEnabled(userID, org, on); err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?err="+url.QueryEscape(err.Error()))
	}
	if on {
		_, _ = led.Balance(userID, h.nowDate())
	}
	msg := "자동 계산을 껐습니다."
	if on {
		msg = "자동 계산을 켰습니다."
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "employee_profiles", SubjectName: userID, Detail: msg})
	return c.Redirect(http.StatusSeeOther, "/admin/leaves?ok="+url.QueryEscape(msg)+"&user_id="+url.QueryEscape(userID))
}

func (h *LeaveHandler) Adjust(c echo.Context) error {
	if !h.canLeaveAdminWrite(c) {
		return echo.ErrForbidden
	}
	userID := strings.TrimSpace(c.FormValue("user_id"))
	if _, err := h.scopedUserOrg(c, userID); err != nil {
		return err
	}
	min, err := parseLeaveDays(c.FormValue("days"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?err="+url.QueryEscape(err.Error())+"&user_id="+url.QueryEscape(userID))
	}
	if err := h.ledger().Adjust(userID, currentUserID(c), c.FormValue("note"), c.FormValue("carry_approver"), min, strings.TrimSpace(c.FormValue("expires_on"))); err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?err="+url.QueryEscape(err.Error())+"&user_id="+url.QueryEscape(userID))
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "leave_grants", SubjectName: userID, Detail: "연차 수동 조정"})
	return c.Redirect(http.StatusSeeOther, "/admin/leaves?ok="+url.QueryEscape("조정했습니다.")+"&user_id="+url.QueryEscape(userID))
}

func (h *LeaveHandler) scopedUserOrg(c echo.Context, userID string) (string, error) {
	if userID == "" {
		return "", echo.ErrBadRequest
	}
	var org string
	err := h.svc.DB.QueryRow(`SELECT COALESCE(org_id,'') FROM users WHERE user_id=?`, userID).Scan(&org)
	if err != nil {
		return "", echo.ErrNotFound
	}
	scope := h.leaveScopeOrg(c)
	if scope != "" && org != scope {
		return "", echo.ErrForbidden
	}
	if org == "" {
		org = currentOrg(c)
	}
	return org, nil
}

func parseLeaveDays(s string) (int, error) {
	s = strings.TrimSpace(s)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("일수를 입력하세요")
	}
	min := int(math.Round(f * float64(leavecalc.DefaultWorkMinutesPerDay)))
	if min == 0 {
		return 0, fmt.Errorf("조정 분(일수)이 없다")
	}
	return min, nil
}

// Correct 95-277: 올해 부여·사용 일수를 사유와 함께 수정한다.
func (h *LeaveHandler) Correct(c echo.Context) error {
	if !h.canLeaveAdminWrite(c) {
		return echo.ErrForbidden
	}
	userID := strings.TrimSpace(c.FormValue("user_id"))
	org, err := h.scopedUserOrg(c, userID)
	if err != nil {
		return err
	}
	back := func(key, msg string) error {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves?"+key+"="+url.QueryEscape(msg)+"&user_id="+url.QueryEscape(userID))
	}
	g, err := parseLeaveDaysZero(c.FormValue("grant_days"), "부여 일수")
	if err != nil {
		return back("err", err.Error())
	}
	u, err := parseLeaveDaysZero(c.FormValue("used_days"), "사용 일수")
	if err != nil {
		return back("err", err.Error())
	}
	res, err := h.ledger().CorrectYear(userID, org, currentUserID(c), c.FormValue("reason"), g, u)
	if err != nil {
		return back("err", leaveErrKorean(err))
	}
	if !res.Changed {
		return back("ok", "변경된 내용이 없어 저장하지 않았습니다.")
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "leave_grants", SubjectName: userID, Detail: "연차 부여·사용 일수 수정"})
	msg := "수정했습니다. 수정 후 잔여 " + leavecalc.FormatDays(res.RemainAfter)
	if res.AdvanceAfter > 0 {
		msg += " (선사용 " + leavecalc.FormatDays(res.AdvanceAfter) + " 포함)"
	}
	if res.ScheduledAfter > 0 {
		msg += " · 예정 " + leavecalc.FormatDays(res.ScheduledAfter)
	}
	return back("ok", msg)
}

func parseLeaveDaysZero(s, label string) (int, error) {
	s = strings.TrimSpace(s)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%s를 0 이상의 숫자로 입력하세요", label)
	}
	m := f * float64(leavecalc.DefaultWorkMinutesPerDay)
	if math.Abs(m-math.Round(m)) > 1e-6 {
		return 0, fmt.Errorf("0.5일 단위로 입력하세요")
	}
	return int(math.Round(m)), nil
}

// leaveErrKorean 화면에 내보내는 오류는 항상 한글이다. 내부 영문 오류는 일반 문구로 바꾼다.
func leaveErrKorean(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, leavecalc.ErrInsufficientBalance) {
		return "연차 잔여가 부족해 반영하지 못했습니다. 사용 일수를 다시 확인하세요."
	}
	msg := err.Error()
	for _, r := range msg {
		if r >= 0xAC00 && r <= 0xD7A3 {
			return msg // 한글 문구는 그대로
		}
	}
	return "처리하지 못했습니다. 입력값을 확인한 뒤 다시 시도하세요."
}
