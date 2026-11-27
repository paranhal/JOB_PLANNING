package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
)

// 95-242: 비젼관리자 전용 「조직원 추가·삭제」. 조직을 고르고, 조직원 체크 후 삭제(조직 미등록으로 이동),
// 추가 버튼으로 전체 사용자 중 체크해 그 조직에 넣는다. 조직관리자·비젼관리자·C-Level 은 여기서 옮기지 않는다.

type memberRow struct {
	UserID, Name, Username, RoleLabel, OrgID, OrgName string
	InSelected                                        bool
	Locked                                            bool
	LockReason                                        string
}

func (h *AuthHandler) isVisionAdminLogin(c echo.Context) bool {
	return loginRole(c) == model.RoleVisionAdmin
}

// memberLock 이 화면에서 소속을 바꿀 수 없는 계정과 이유. 빈 문자열이면 바꿀 수 있다.
func memberLock(u model.User) string {
	switch model.NormalizeRole(u.Role) {
	case model.RoleVisionAdmin:
		return "비젼관리자"
	case model.RoleOrgAdmin:
		return "조직관리자"
	case model.RoleCLevel:
		return "C-Level"
	}
	return ""
}

func (h *AuthHandler) orgNameMap() map[string]string {
	out := map[string]string{}
	if h.orgRepo == nil {
		return out
	}
	if rows, err := h.orgRepo.List(); err == nil {
		for _, r := range rows {
			out[r.OrgID] = r.OrgName
		}
	}
	return out
}

// buildVisionMembersView 선택한 조직의 조직원·전체 사용자·조직 미등록 사용자.
func (h *AuthHandler) buildVisionMembersView(orgID string) (members, all, unreg []memberRow) {
	names := h.orgNameMap()
	users, _ := h.userRepo.ListAll()
	for _, u := range users {
		r := memberRow{
			UserID: u.UserID, Name: strings.TrimSpace(u.FullName), Username: u.Username,
			RoleLabel: roleLabelFor(u.Role), OrgID: strings.TrimSpace(u.OrgID), OrgName: names[strings.TrimSpace(u.OrgID)],
			InSelected: orgID != "" && strings.TrimSpace(u.OrgID) == orgID,
			LockReason: memberLock(u),
		}
		r.Locked = r.LockReason != ""
		if model.IsUnassignedOrg(r.OrgID) {
			r.OrgID = ""
			r.OrgName = "조직 미등록"
		} else if r.OrgName == "" {
			r.OrgName = r.OrgID
		}
		all = append(all, r)
		if r.InSelected {
			members = append(members, r)
		}
		if r.OrgID == "" && !r.Locked {
			unreg = append(unreg, r)
		}
	}
	return
}

func roleLabelFor(role string) string {
	return model.RoleLabel(model.NormalizeRole(role))
}

// attachVisionMembers 비젼관리자 화면: 조직 드롭다운, 선택 조직의 조직원, 전체 사용자, 조직 미등록 사용자.
func (h *AuthHandler) attachVisionMembers(c echo.Context, data map[string]interface{}, home string) {
	orgID := strings.TrimSpace(c.QueryParam("org"))
	var orgs []model.Org
	if h.orgRepo != nil {
		if rows, err := h.orgRepo.List(); err == nil {
			for _, r := range rows {
				if r.IsActive {
					orgs = append(orgs, r.Org)
				}
			}
		}
	}
	if orgID == "" {
		orgID = home
	}
	if orgID == "" && len(orgs) > 0 {
		orgID = orgs[0].OrgID
	}
	orgName := orgID
	for _, o := range orgs {
		if o.OrgID == orgID {
			orgName = o.OrgName
		}
	}
	members, all, unreg := h.buildVisionMembersView(orgID)
	data["VisionAdmin"] = true
	data["VOrgs"] = orgs
	data["VOrgID"] = orgID
	data["VOrgName"] = orgName
	data["VMembers"] = members
	data["VAll"] = all
	data["VUnreg"] = unreg
	data["OrgID"] = orgID
	data["OrgName"] = orgName
}

func membersURL(orgID, key, msg string) string {
	u := "/admin/my-org/members?org=" + url.QueryEscape(orgID)
	if key != "" {
		u += "&" + key + "=" + url.QueryEscape(msg)
	}
	return u
}

func (h *AuthHandler) memberTargetOrg(c echo.Context) (string, error) {
	orgID := strings.TrimSpace(c.FormValue("org_id"))
	if orgID == "" {
		return "", echo.NewHTTPError(http.StatusBadRequest, "조직을 선택하세요")
	}
	if h.orgRepo == nil {
		return "", echo.ErrNotFound
	}
	if o, _ := h.orgRepo.Get(orgID); o == nil {
		return "", echo.ErrNotFound
	}
	return orgID, nil
}

func formUserIDs(c echo.Context) []string {
	_ = c.Request().ParseForm()
	seen := map[string]bool{}
	var out []string
	for _, id := range c.Request().Form["user_id"] {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// MembersAdd 선택한 사용자를 조직에 넣는다(타 조직·미등록 모두). 비젼관리자 전용.
func (h *AuthHandler) MembersAdd(c echo.Context) error {
	if !h.isVisionAdminLogin(c) || isReadOnly(c) {
		return h.forbidden(c)
	}
	orgID, err := h.memberTargetOrg(c)
	if err != nil {
		return err
	}
	ids := formUserIDs(c)
	if len(ids) == 0 {
		return c.Redirect(http.StatusSeeOther, membersURL(orgID, "err", "추가할 사용자를 체크하세요"))
	}
	added, moved, skipped := 0, 0, 0
	for _, id := range ids {
		u, _ := h.userRepo.GetByID(id)
		if u == nil || memberLock(*u) != "" {
			skipped++
			continue
		}
		before := strings.TrimSpace(u.OrgID)
		if model.IsUnassignedOrg(before) {
			before = ""
		}
		if before == orgID {
			skipped++
			continue
		}
		u.OrgID = orgID
		if err := h.userRepo.UpdateAudited(u, "조직원 추가", fmt.Sprintf("조직 %q → %q", before, orgID),
			fmt.Sprintf(`{"org_id":%q}`, before), fmt.Sprintf(`{"org_id":%q}`, orgID)); err != nil {
			return c.Redirect(http.StatusSeeOther, membersURL(orgID, "err", err.Error()))
		}
		h.syncProfileOrg(id, orgID)
		added++
		if before != "" {
			moved++
		}
	}
	msg := fmt.Sprintf("%d명을 조직에 추가했습니다.", added)
	if moved > 0 {
		msg += fmt.Sprintf(" 이 중 %d명은 다른 조직에서 옮겼습니다.", moved)
	}
	if skipped > 0 {
		msg += fmt.Sprintf(" (조직관리자·비젼관리자·C-Level이거나 이미 이 조직인 %d명은 제외)", skipped)
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "users", SubjectName: orgID, Detail: "조직원 추가 " + fmt.Sprint(added)})
	return c.Redirect(http.StatusSeeOther, membersURL(orgID, "ok", msg))
}

// MembersRemove 선택한 조직원을 조직에서 퇴출한다(조직 미등록 사용자로 이동). 계정은 남는다.
func (h *AuthHandler) MembersRemove(c echo.Context) error {
	if !h.isVisionAdminLogin(c) || isReadOnly(c) {
		return h.forbidden(c)
	}
	orgID, err := h.memberTargetOrg(c)
	if err != nil {
		return err
	}
	ids := formUserIDs(c)
	if len(ids) == 0 {
		return c.Redirect(http.StatusSeeOther, membersURL(orgID, "err", "삭제할 조직원을 체크하세요"))
	}
	removed, skipped := 0, 0
	for _, id := range ids {
		u, _ := h.userRepo.GetByID(id)
		if u == nil || strings.TrimSpace(u.OrgID) != orgID || memberLock(*u) != "" {
			skipped++
			continue
		}
		u.OrgID = model.OrgIDUnassigned
		if err := h.userRepo.UpdateAudited(u, "조직원 퇴출", fmt.Sprintf("조직 %q → 미등록", orgID),
			fmt.Sprintf(`{"org_id":%q}`, orgID), fmt.Sprintf(`{"org_id":%q}`, model.OrgIDUnassigned)); err != nil {
			return c.Redirect(http.StatusSeeOther, membersURL(orgID, "err", err.Error()))
		}
		h.syncProfileOrg(id, model.OrgIDUnassigned)
		removed++
	}
	msg := fmt.Sprintf("%d명을 조직에서 삭제했습니다. 계정은 「조직 미등록 사용자」로 남습니다.", removed)
	if skipped > 0 {
		msg += fmt.Sprintf(" (조직관리자·비젼관리자·C-Level이거나 이 조직원이 아닌 %d명은 제외)", skipped)
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK, TargetTable: "users", SubjectName: orgID, Detail: "조직원 퇴출 " + fmt.Sprint(removed)})
	return c.Redirect(http.StatusSeeOther, membersURL(orgID, "ok", msg))
}

// syncProfileOrg 휴가·결재가 읽는 employee_profiles.org_id 를 users.org_id 와 맞춘다(행이 있을 때만).
func (h *AuthHandler) syncProfileOrg(userID, orgID string) {
	if h.userRepo == nil {
		return
	}
	h.userRepo.SyncProfileOrg(userID, orgID)
}
