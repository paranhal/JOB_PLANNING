package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/repository"
	"customer-support/internal/service/leavecalc"
	"customer-support/internal/service/leaveledger"
)

// leaveHROrgID 경영지원팀 조직. app_settings.leave_hr_org_id 가 있으면 그 값, 없으면 이름에 「경영지원」이 든 조직.
func (h *LeaveHandler) leaveHROrgID() string {
	var v string
	_ = h.svc.DB.QueryRow(`SELECT COALESCE(setting_value,'') FROM app_settings WHERE setting_key='leave_hr_org_id'`).Scan(&v)
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	_ = h.svc.DB.QueryRow(`SELECT org_id FROM orgs WHERE org_name LIKE '%경영지원%' ORDER BY org_id LIMIT 1`).Scan(&v)
	return v
}

// OpeningRow 초기 연차 입력 화면의 한 행.
type OpeningRow struct {
	UserID, Name, OrgName, HireDate string
	Registered                      bool
	RemainLabel                     string
}

func (h *LeaveHandler) openingRows(c echo.Context) ([]OpeningRow, error) {
	led := h.ledger()
	members, err := led.OrgMemberRows(h.leaveScopeOrg(c), h.nowDate())
	if err != nil {
		return nil, err
	}
	out := make([]OpeningRow, 0, len(members))
	for _, m := range members {
		r := OpeningRow{UserID: m.UserID, Name: m.Name, OrgName: m.OrgName, HireDate: m.HireDate, Registered: m.Snapshot.Registered}
		if m.Snapshot.Registered {
			r.RemainLabel = m.Snapshot.RemainLabel
		}
		out = append(out, r)
	}
	return out, nil
}

func (h *LeaveHandler) OpeningForm(c echo.Context) error {
	if !h.canLeaveAdmin(c) {
		return echo.ErrForbidden
	}
	rows, err := h.openingRows(c)
	if err != nil {
		return err
	}
	todo := 0
	for _, r := range rows {
		if !r.Registered {
			todo++
		}
	}
	year := h.nowDate()
	if len(year) >= 4 {
		year = year[:4]
	}
	return c.Render(http.StatusOK, "leave/opening.html", map[string]interface{}{
		"Title":    "직원 초기 연차 입력",
		"Active":   NavLeaveAdmin,
		"Rows":     rows,
		"Todo":     todo,
		"Year":     year,
		"ShowOrg":  h.leaveScopeOrg(c) == "",
		"CanWrite": h.canLeaveAdminWrite(c),
		"OK":       strings.TrimSpace(c.QueryParam("ok")),
		"Error":    strings.TrimSpace(c.QueryParam("err")),
	})
}

func parseOpeningDays(s string) (int, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, true, fmt.Errorf("일수는 0 이상의 숫자로 입력하세요")
	}
	return int(f*float64(leavecalc.DefaultWorkMinutesPerDay) + 0.5), true, nil
}

func (h *LeaveHandler) OpeningSave(c echo.Context) error {
	if !h.canLeaveAdminWrite(c) {
		return echo.ErrForbidden
	}
	year, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("year")))
	form, _ := c.FormParams()
	var in []leaveledger.OpeningInput
	names := map[string]string{}
	for k, vs := range form {
		if !strings.HasPrefix(k, "grant-") || len(vs) == 0 {
			continue
		}
		uid := strings.TrimPrefix(k, "grant-")
		g, has, err := parseOpeningDays(vs[0])
		if err != nil {
			return c.Redirect(http.StatusSeeOther, "/admin/leaves/opening?err="+url.QueryEscape(err.Error()))
		}
		if !has {
			continue // 비워 둔 직원은 건너뜀
		}
		u, _, err := parseOpeningDays(c.FormValue("used-" + uid))
		if err != nil {
			return c.Redirect(http.StatusSeeOther, "/admin/leaves/opening?err="+url.QueryEscape(err.Error()))
		}
		org, err := h.scopedUserOrg(c, uid) // 범위 밖 직원은 403
		if err != nil {
			return err
		}
		var nm string
		_ = h.svc.DB.QueryRow(`SELECT COALESCE(NULLIF(TRIM(full_name),''), username) FROM users WHERE user_id=?`, uid).Scan(&nm)
		names[uid] = nm
		in = append(in, leaveledger.OpeningInput{UserID: uid, OrgID: org, HireDate: strings.TrimSpace(c.FormValue("hire-" + uid)), GrantMin: g, UsedMin: u})
	}
	if len(in) == 0 {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves/opening?err="+url.QueryEscape("입력한 직원이 없습니다. 부여 일수를 입력하세요"))
	}
	led := h.ledger()
	if h.svc != nil {
		led.Now = h.svc.Now
	}
	rep, err := led.ApplyOpening(in, year, names)
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/leaves/opening?err="+url.QueryEscape(err.Error()))
	}
	msg := fmt.Sprintf("%d명의 초기 연차를 저장했습니다.", rep.Applied)
	if rep.Skipped > 0 {
		msg += fmt.Sprintf(" 이미 등록된 %d명(%s)은 건너뛰었습니다(이미 등록된 직원의 부여·사용 일수는 휴가 관리의 「수정」 버튼으로 고칩니다).", rep.Skipped, strings.Join(rep.SkippedNames, ", "))
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionCreate, Result: auditlog.ResultOK, TargetTable: "leave_grants",
		Detail: fmt.Sprintf("초기 연차 직접 입력 %d명", rep.Applied)})
	return c.Redirect(http.StatusSeeOther, "/admin/leaves/opening?ok="+url.QueryEscape(msg))
}

var _ = repository.OrgAll
