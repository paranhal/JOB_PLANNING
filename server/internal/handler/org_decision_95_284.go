package handler

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-284 §4.2: 소속≠수행 조직 건의 선택 화면. 선택 전에는 저장하지 않는다.
// 담당자 변경 경로가 소속 조직 밖 사람을 만나면(checkAssigneeInOrg) 이 화면 주소를 안내한다.

// orgDecisionHref 선택 화면 주소. to 는 새로 지정하려던 담당자 user_id(없을 수 있다).
func orgDecisionHref(kind, id, to string) string {
	q := url.Values{}
	q.Set("kind", kind)
	q.Set("id", id)
	if to = strings.TrimSpace(to); to != "" {
		q.Set("to", to)
	}
	return "/org-decision?" + q.Encode()
}

// orgDecisionMayDecide 이 건의 소속을 정할 수 있는 사람: 소속 조직의 조직관리자·관리자, 비젼관리자. 읽기 전용은 불가.
func orgDecisionMayDecide(c echo.Context, t *repository.OrgDecisionTarget) bool {
	if t == nil || isReadOnly(c) {
		return false
	}
	switch currentRole(c) {
	case model.RoleVisionAdmin:
		return true
	case model.RoleAdmin, model.RoleOrgAdmin:
		org := currentOrg(c)
		return org != "" && (org == repository.OrgAll || org == strings.TrimSpace(t.OrgID))
	}
	return false
}

func (h *AuthHandler) orgDecisionLoad(c echo.Context) (*repository.OrgDecisionTarget, error) {
	repo := repository.NewOrgDecisionRepo(h.db)
	t, err := repo.Load(strings.TrimSpace(c.FormValue("kind")), strings.TrimSpace(c.FormValue("id")))
	if err != nil {
		return nil, echo.ErrNotFound
	}
	if !orgDecisionMayDecide(c, t) {
		return nil, echo.ErrNotFound
	}
	return t, nil
}

// OrgDecisionForm GET /org-decision?kind=&id=&to=
func (h *AuthHandler) OrgDecisionForm(c echo.Context) error {
	t, err := h.orgDecisionLoad(c)
	if err != nil {
		return err
	}
	names := h.orgNameMap()
	to := strings.TrimSpace(c.QueryParam("to"))
	var toUser *model.User
	if to != "" {
		toUser, _ = h.userRepo.GetByID(to)
	}
	toOrg := ""
	if toUser != nil {
		toOrg = strings.TrimSpace(toUser.OrgID)
	}
	own, _ := h.userRepo.ListAssignable(t.OrgID)
	data := map[string]interface{}{
		"Title":       "소속·수행 조직 선택",
		"T":           t,
		"OrgName":     names[t.OrgID],
		"ToUser":      toUser,
		"ToOrgName":   names[toOrg],
		"CanTransfer": toUser != nil && toOrg != "" && toOrg != t.OrgID && t.Kind != repository.OrgDecisionVisit,
		"CanKeep":     toUser != nil && toOrg != "" && toOrg != t.OrgID,
		"OwnUsers":    own,
		"FlashErr":    strings.TrimSpace(c.QueryParam("err")),
	}
	return c.Render(http.StatusOK, "admin/org_decision.html", data)
}

// OrgDecisionApply POST /org-decision
func (h *AuthHandler) OrgDecisionApply(c echo.Context) error {
	t, err := h.orgDecisionLoad(c)
	if err != nil {
		return err
	}
	choice := strings.TrimSpace(c.FormValue("choice"))
	assignee := strings.TrimSpace(c.FormValue("to"))
	if choice == repository.OrgChoiceChange {
		assignee = strings.TrimSpace(c.FormValue("own_assignee"))
	}
	back := orgDecisionHref(t.Kind, t.ID, c.FormValue("to"))
	if err := repository.NewOrgDecisionRepo(h.db).Apply(repository.OrgDecisionInput{
		Kind: t.Kind, ID: t.ID, Choice: choice, NewAssigneeID: assignee,
		Reason: c.FormValue("reason"), ActorID: currentUserID(c), Actor: currentUserDisplayName(c),
	}); err != nil {
		return c.Redirect(http.StatusSeeOther, back+"&err="+url.QueryEscape(err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, orgDecisionDoneHref(t))
}

func orgDecisionDoneHref(t *repository.OrgDecisionTarget) string {
	switch t.Kind {
	case repository.OrgDecisionAS:
		return "/as/" + url.PathEscape(t.ID)
	case repository.OrgDecisionVisit:
		return "/maintenance/visits/" + url.PathEscape(t.ID)
	}
	return "/workboard/tasks/" + url.PathEscape(t.ID)
}

// errAssigneeOtherOrgDecision 담당자가 다른 조직 사람일 때 400 대신 선택 화면 주소를 알려 준다(저장하지 않는다).
func errAssigneeOtherOrgDecision(kind, id, uid string) error {
	return echo.NewHTTPError(http.StatusConflict, errAssigneeSameOrg+" — 소속 조직과 담당자 조직이 다르면 "+orgDecisionHref(kind, id, uid)+" 에서 처리 방식을 선택하세요")
}

// checkAssigneeOrDecide checkAssigneeInOrg 와 같되, 담당자가 「다른 조직의 실제 직원」이면 선택 화면 안내(409)로 막는다.
// 어느 쪽이든 선택 전에는 저장하지 않는다. kind·id 를 모르는 경로는 기존 checkAssigneeInOrg 를 쓴다.
func checkAssigneeOrDecide(users *repository.UserRepo, kind, id, orgID, name, uid, prev string) error {
	err := checkAssigneeInOrg(users, orgID, name, uid, prev)
	if err == nil || strings.TrimSpace(kind) == "" || strings.TrimSpace(id) == "" || users == nil {
		return err
	}
	var who *repository.UserOrgBrief
	if u := strings.TrimSpace(uid); u != "" {
		who = users.FindStaffAnyOrg(u)
	}
	if who == nil && strings.TrimSpace(name) != "" {
		who = users.FindStaffAnyOrg(name)
	}
	if who != nil && who.OrgID != "" && who.OrgID != strings.TrimSpace(orgID) {
		return errAssigneeOtherOrgDecision(kind, id, who.UserID)
	}
	return err
}
