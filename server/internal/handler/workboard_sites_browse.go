package handler

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-258: 업무 등록·업무 상세의 사이트 일괄 선택 — 고객 구분·시도·시군구·검색어로 둘러보기, 선택은 쉼표 단일 필드(site_ids).

// expandSiteIDsCSV 쉼표로 이은 site_ids 를 반복 필드 site_id 로 풀어 넣는다. 그 뒤의 모든 읽기(Form["site_id"])가 그대로 동작한다.
// 일괄 선택은 수천 곳이 될 수 있어 폼 항목 수·URL 길이 한도를 피하려고 하나의 필드로 보낸다.
func expandSiteIDsCSV(c echo.Context) {
	req := c.Request()
	_ = req.ParseForm()
	if strings.HasPrefix(req.Header.Get(echo.HeaderContentType), echo.MIMEMultipartForm) {
		_ = req.ParseMultipartForm(32 << 20)
	}
	vals := req.Form["site_ids"]
	if len(vals) == 0 {
		return
	}
	var ids []string
	for _, v := range vals {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	req.Form["site_id"] = append(req.Form["site_id"], ids...)
	delete(req.Form, "site_ids")
	if req.PostForm != nil {
		req.PostForm["site_id"] = append(req.PostForm["site_id"], ids...)
		delete(req.PostForm, "site_ids")
	}
}

// BrowseSites GET /workboard/sites/browse — 사이트 둘러보기. project_id 가 있으면 그 사업에 등록된 사이트만.
// 파라미터: industry · sido · sigungu · q · page · page_size(최대 200) · ids_only=1.
func (h *WorkboardHandler) BrowseSites(c echo.Context) error {
	if !hasPerm(c, model.PermWorkboard) || currentRole(c) == model.RoleCLevel || isReadOnly(c) || h.customerRepo == nil {
		return echo.ErrForbidden
	}
	q := repository.SiteBrowseQuery{
		Industry: strings.TrimSpace(c.QueryParam("industry")),
		Sido:     strings.TrimSpace(c.QueryParam("sido")),
		Sigungu:  strings.TrimSpace(c.QueryParam("sigungu")),
		Q:        strings.TrimSpace(c.QueryParam("q")),
		IDsOnly:  c.QueryParam("ids_only") == "1",
	}
	if pid := strings.TrimSpace(c.QueryParam("project_id")); pid != "" {
		if _, err := h.repo.ProjectOrgID(pid); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "사업을 찾을 수 없습니다")
		}
		if err := h.assertProjectLinkable(c, pid); err != nil {
			return err
		}
		q.ProjectID = pid
	}
	q.Page, _ = strconv.Atoi(c.QueryParam("page"))
	q.PageSize, _ = strconv.Atoi(c.QueryParam("page_size"))
	if q.Industry != "" && !salesBrowseIndustryOK(q.Industry) {
		return echo.NewHTTPError(http.StatusBadRequest, "고객 구분이 올바르지 않습니다")
	}
	// 사업이 정해져 있으면 그 사업의 사이트만 나오므로 조건 없이도 목록을 준다. 아니면 구분·시도나 2글자 이상 검색어가 필요하다.
	if q.ProjectID == "" && q.Industry == "" && q.Sido == "" && q.Sigungu == "" && utf8.RuneCountInString(q.Q) < 2 {
		return c.JSON(http.StatusOK, &repository.SiteBrowseResult{Items: []repository.SiteBrowseItem{}, Regions: []repository.SiteBrowseRegion{}, Page: 1, PageSize: repository.BrowseDefaultPageSize})
	}
	res, err := h.customerRepo.BrowseSites(q)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, res)
}
