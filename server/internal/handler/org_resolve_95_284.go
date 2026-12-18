package handler

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-284 §4.4: 동기화가 기록한 「소속 선택 대기」 목록. 비젼관리자·관리자는 전체, 조직관리자는 자기 조직 건만.

func orgResolveScope(c echo.Context) (string, bool) {
	if isReadOnly(c) {
		return "", false
	}
	switch currentRole(c) {
	case model.RoleVisionAdmin, model.RoleAdmin:
		return repository.OrgAll, true
	case model.RoleOrgAdmin:
		if o := currentOrg(c); o != "" && o != repository.OrgAll {
			return o, true
		}
	}
	return "", false
}

func (h *AuthHandler) OrgResolveList(c echo.Context) error {
	scope, ok := orgResolveScope(c)
	if !ok {
		return echo.ErrNotFound
	}
	rows, err := repository.ListOrgPending(h.db, scope, repository.OrgPendingOpen)
	if err != nil {
		return err
	}
	return c.Render(http.StatusOK, "admin/org_resolve.html", map[string]interface{}{
		"Title": "소속 선택 대기", "Rows": rows, "Names": h.orgNameMap(),
		"FlashOK": c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
	})
}

func (h *AuthHandler) OrgResolveApply(c echo.Context) error {
	scope, ok := orgResolveScope(c)
	if !ok {
		return echo.ErrNotFound
	}
	form, _ := c.FormParams()
	var ids []int64
	for _, s := range form["id"] {
		if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			ids = append(ids, n)
		}
	}
	if len(ids) == 0 {
		return c.Redirect(http.StatusSeeOther, "/admin/org-resolve?err="+url.QueryEscape("처리할 항목을 선택해 주세요"))
	}
	n, err := repository.ResolveOrgPending(h.db, ids, strings.TrimSpace(c.FormValue("action")), c.FormValue("reason"), currentUserID(c), currentUserDisplayName(c), scope)
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/admin/org-resolve?err="+url.QueryEscape(err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, "/admin/org-resolve?ok="+url.QueryEscape(strconv.Itoa(n)+"건 처리했습니다"))
}
