package handler

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/repository"
)

// 95-236: 영업 사업의 대상 사이트 — 검색·추가·제외·빼기. 방문 완료는 활동(방법=방문)에서 계산한다.

func salesSitesBack(id, key, msg string) string {
	return "/sales/" + id + "?" + key + "=" + url.QueryEscape(msg) + "#sales-sites"
}

// SiteSearch GET /sales/sites/search?q=&selected= — 사이트(고객) 검색. 작성 권한이 있어야 한다.
func (h *SalesHandler) SiteSearch(c echo.Context) error {
	if !canWriteSales(c) || h.wbRepo == nil {
		return echo.ErrForbidden
	}
	var selected []string
	for _, id := range strings.Split(c.QueryParam("selected"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			selected = append(selected, id)
		}
	}
	list, err := h.wbRepo.SearchWorkTaskCustomers(c.QueryParam("q"), "", selected, 20)
	if err != nil {
		return err
	}
	if list == nil {
		list = []repository.WorkTaskSite{}
	}
	return c.JSON(http.StatusOK, siteLookupHits(list))
}

// AddSites POST /sales/:id/sites — 사이트를 추가한다(sales_site_id 반복).
func (h *SalesHandler) AddSites(c echo.Context) error {
	p, err := h.loadManagedSales(c)
	if err != nil {
		return err
	}
	_ = c.Request().ParseForm()
	n, err := h.repo.AddSalesSites(p.SalesID, c.Request().PostForm["sales_site_id"], ctxString(c, "user_name"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "site_warn", err.Error()))
	}
	if n > 0 {
		accessLog(c, auditlog.Record{Action: auditlog.ActionCreate, Result: auditlog.ResultOK,
			TargetTable: "sales_project_sites", SubjectName: p.SalesID, Detail: "영업 사업 사이트 추가 " + itoaSites(n) + "곳"})
	}
	return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "ok", "sites"))
}

// ExcludeSite POST /sales/:id/sites/:cid/exclude — 사유를 받아 제외(분모에서 뺀다).
func (h *SalesHandler) ExcludeSite(c echo.Context) error {
	return h.siteMutate(c, func(id, cid string) error {
		return h.repo.SetSalesSiteExcluded(id, cid, c.FormValue("reason"), true)
	}, "사이트 제외")
}

// RestoreSite POST /sales/:id/sites/:cid/restore — 제외 해제.
func (h *SalesHandler) RestoreSite(c echo.Context) error {
	return h.siteMutate(c, func(id, cid string) error {
		return h.repo.SetSalesSiteExcluded(id, cid, "", false)
	}, "사이트 제외 해제")
}

// RemoveSite POST /sales/:id/sites/:cid/remove — 목록에서 뺀다(활동이 연결돼 있으면 불가).
func (h *SalesHandler) RemoveSite(c echo.Context) error {
	return h.siteMutate(c, func(id, cid string) error {
		return h.repo.RemoveSalesSite(id, cid)
	}, "사이트 삭제")
}

func (h *SalesHandler) siteMutate(c echo.Context, fn func(id, cid string) error, what string) error {
	p, err := h.loadManagedSales(c)
	if err != nil {
		return err
	}
	cid := strings.TrimSpace(c.Param("cid"))
	if err := fn(p.SalesID, cid); err != nil {
		return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "site_warn", err.Error()))
	}
	accessLog(c, auditlog.Record{Action: auditlog.ActionUpdate, Result: auditlog.ResultOK,
		TargetTable: "sales_project_sites", SubjectName: p.SalesID, Detail: "영업 사업 " + what + " " + cid})
	return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "ok", "sites"))
}

func itoaSites(n int) string {
	if n <= 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
