package handler

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"customer-support/internal/auditlog"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-236: 영업 사업의 대상 사이트 — 검색·추가·제외·빼기. 방문 완료는 활동(방법=방문)에서 계산한다.

func salesSitesBack(id, key, msg string, extra ...string) string {
	q := key + "=" + url.QueryEscape(msg)
	for _, e := range extra {
		q += "&" + e
	}
	return "/sales/" + id + "?" + q + "#sales-sites"
}

// salesSiteIDsFromForm 요청의 사이트 ID. 쉼표로 이은 sales_site_ids(대량 선택용, 폼 항목 수 한도를 피한다)와
// 반복 필드 sales_site_id 를 모두 받는다. 중복은 서버가 합친다.
func salesSiteIDsFromForm(c echo.Context) []string {
	_ = c.Request().ParseForm()
	_ = c.Request().ParseMultipartForm(32 << 20)
	var out []string
	for _, v := range c.Request().Form["sales_site_ids"] {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
	}
	return append(out, c.Request().Form["sales_site_id"]...)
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
	added, skipped, err := h.repo.AddSalesSites(p.SalesID, salesSiteIDsFromForm(c), ctxString(c, "user_name"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "site_warn", err.Error()))
	}
	if added > 0 {
		accessLog(c, auditlog.Record{Action: auditlog.ActionCreate, Result: auditlog.ResultOK,
			TargetTable: "sales_project_sites", SubjectName: p.SalesID, Detail: "영업 사업 사이트 추가 " + itoaSites(added) + "곳"})
	}
	return c.Redirect(http.StatusSeeOther, salesSitesBack(p.SalesID, "ok", "sites", "site_added="+itoaSites(added), "site_skipped="+itoaSites(skipped)))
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

// SiteBrowse GET /sales/sites/browse — 구분·시도·시군구·검색어로 사이트를 둘러본다(95-258).
// 응답: {total, page, page_size, items, regions, ids(ids_only 일 때)}. page_size 는 최대 200.
func (h *SalesHandler) SiteBrowse(c echo.Context) error {
	if !canWriteSales(c) || h.customerRepo == nil {
		return echo.ErrForbidden
	}
	q := repository.SiteBrowseQuery{
		Industry:       strings.TrimSpace(c.QueryParam("industry")),
		Sido:           strings.TrimSpace(c.QueryParam("sido")),
		Sigungu:        strings.TrimSpace(c.QueryParam("sigungu")),
		Q:              strings.TrimSpace(c.QueryParam("q")),
		ExcludeSalesID: strings.TrimSpace(c.QueryParam("exclude_sales_id")),
		IDsOnly:        c.QueryParam("ids_only") == "1",
	}
	q.Page, _ = strconv.Atoi(c.QueryParam("page"))
	q.PageSize, _ = strconv.Atoi(c.QueryParam("page_size"))
	if q.Industry != "" && !salesBrowseIndustryOK(q.Industry) {
		return echo.NewHTTPError(http.StatusBadRequest, "고객 구분이 올바르지 않습니다")
	}
	// 구분·시도·시군구를 고르지 않으면 검색어가 2글자 이상이어야 한다(전체 목록을 한꺼번에 내려주지 않는다).
	if q.Industry == "" && q.Sido == "" && q.Sigungu == "" && utf8.RuneCountInString(q.Q) < 2 {
		return c.JSON(http.StatusOK, &repository.SiteBrowseResult{Items: []repository.SiteBrowseItem{}, Regions: []repository.SiteBrowseRegion{}, Page: 1, PageSize: repository.BrowseDefaultPageSize})
	}
	res, err := h.customerRepo.BrowseSites(q)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}

// salesBrowseIndustryOK 구분은 기존 업종 선택지(model.IndustryOptions)만 받는다.
func salesBrowseIndustryOK(v string) bool {
	for _, o := range model.IndustryOptions {
		if o == v {
			return true
		}
	}
	return false
}

// 활동 폼의 「방문 사이트」는 이 개수를 넘으면 목록 대신 검색 입력으로 바뀐다(3,000곳이어도 option 을 그리지 않는다).
const salesActivitySiteSelectMax = 100

const salesSitePageSize = 50

type salesSitePage struct {
	Rows               []model.SalesSite
	Page, Pages        int
	PageSize, Total    int
	Q, Status          string
	PrevHref, NextHref string
}

// pageSalesSites 사업 사이트를 상태·검색어로 거르고 쪽으로 나눈다(상세 카드가 3,000곳이어도 한 쪽만 그린다).
func pageSalesSites(all []model.SalesSite, q, status, pageRaw, base string) salesSitePage {
	pg := salesSitePage{PageSize: salesSitePageSize, Q: q, Status: status}
	needle := strings.ToLower(q)
	var list []model.SalesSite
	for _, st := range all {
		switch status {
		case "pending":
			if st.Excluded || st.Visited {
				continue
			}
		case "visited":
			if st.Excluded || !st.Visited {
				continue
			}
		case "excluded":
			if !st.Excluded {
				continue
			}
		default:
			pg.Status = ""
		}
		if needle != "" && !strings.Contains(strings.ToLower(st.Name+" "+st.ParentName+" "+st.Region), needle) {
			continue
		}
		list = append(list, st)
	}
	pg.Total = len(list)
	pg.Pages = (pg.Total + pg.PageSize - 1) / pg.PageSize
	if pg.Pages < 1 {
		pg.Pages = 1
	}
	pg.Page, _ = strconv.Atoi(pageRaw)
	if pg.Page < 1 {
		pg.Page = 1
	}
	if pg.Page > pg.Pages {
		pg.Page = pg.Pages
	}
	a := (pg.Page - 1) * pg.PageSize
	b := a + pg.PageSize
	if b > len(list) {
		b = len(list)
	}
	if a < len(list) {
		pg.Rows = list[a:b]
	}
	href := func(n int) string {
		v := url.Values{}
		if q != "" {
			v.Set("site_q", q)
		}
		if pg.Status != "" {
			v.Set("site_status", pg.Status)
		}
		v.Set("site_page", strconv.Itoa(n))
		return base + "?" + v.Encode() + "#sales-sites"
	}
	pg.PrevHref, pg.NextHref = href(pg.Page-1), href(pg.Page+1)
	return pg
}

// SiteFind GET /sales/:id/sites/find?q=&id= — 활동 폼의 방문 사이트 검색(이 사업에 등록된, 제외되지 않은 사이트). 최대 20건.
func (h *SalesHandler) SiteFind(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	sales := strings.TrimSpace(c.Param("id"))
	if _, err := h.repo.Get(sales); err != nil {
		return echo.ErrNotFound
	}
	sites, err := h.repo.ListSalesSites(sales)
	if err != nil {
		return err
	}
	needle := strings.ToLower(strings.TrimSpace(c.QueryParam("q")))
	id := strings.TrimSpace(c.QueryParam("id"))
	type hit struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Visited bool   `json:"visited"`
	}
	out := []hit{}
	for _, st := range sites {
		if id != "" {
			if st.CustomerID == id {
				out = append(out, hit{st.CustomerID, st.Name, st.Visited})
			}
			continue
		}
		if st.Excluded || needle == "" || !strings.Contains(strings.ToLower(st.Name+" "+st.ParentName+" "+st.Region), needle) {
			continue
		}
		out = append(out, hit{st.CustomerID, st.Name, st.Visited})
		if len(out) >= 20 {
			break
		}
	}
	return c.JSON(http.StatusOK, out)
}
