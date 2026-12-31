package handler

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/repository"
)

// 95-294 §6.4 사업 사이트 계약 정보.

func (h *MaintenanceHandler) contractSite(c echo.Context) (*repository.ContractSite, error) {
	site, err := h.repo.ContractSite(c.Param("site_id"))
	if err != nil {
		return nil, err
	}
	if site == nil || !repository.VisibleInOrg(site.OrgID, currentOrg(c)) {
		return nil, echo.NewHTTPError(http.StatusNotFound, "사이트를 찾을 수 없습니다")
	}
	return site, nil
}

func (h *MaintenanceHandler) SiteContracts(c echo.Context) error {
	site, err := h.contractSite(c)
	if err != nil {
		return err
	}
	list, err := h.repo.ListSiteContracts(site.ID)
	if err != nil {
		return err
	}
	type view struct {
		repository.SiteContract
		AmountText string
	}
	var items []view
	for _, it := range list {
		items = append(items, view{it, commaAmount(it.Amount)})
	}
	return c.Render(http.StatusOK, "maintenance/site_contracts.html", map[string]interface{}{
		"Title": "계약 정보", "Active": NavMaintenance, "Site": site, "Contracts": items,
		"CanEdit": canEditMaintenanceSchedule(c), "FlashOK": c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
	})
}

func (h *MaintenanceHandler) SaveSiteContract(c echo.Context) error {
	if !canEditMaintenanceSchedule(c) {
		return echo.ErrForbidden
	}
	site, err := h.contractSite(c)
	if err != nil {
		return err
	}
	back := func(key, msg string) error {
		return c.Redirect(http.StatusSeeOther, "/maintenance/contracts/"+url.PathEscape(site.ID)+"?"+url.Values{key: {msg}}.Encode())
	}
	get := func(k string) string { return strings.TrimSpace(c.FormValue(k)) }
	amount, err := parseAmount(get("amount"))
	if err != nil {
		return back("err", "계약금액: "+err.Error())
	}
	v := repository.SiteImportContract{ContractNo: get("contract_no"), StartDate: get("start_date"), EndDate: get("end_date"), Amount: amount,
		VatIncluded: get("vat_included") == "1", ContactName: get("contact_name"), ContactPhone: get("contact_phone"), Note: get("note")}
	if err := h.repo.SaveSiteContract(site.OrgID, site.ID, get("contract_id"), v, currentUserDisplayName(c)); err != nil {
		return back("err", err.Error())
	}
	return back("ok", "계약 정보를 저장했습니다")
}

// ProjectContracts 사업 상세에서 들어오는 사이트별 계약 목록.
func (h *MaintenanceHandler) ProjectContracts(c echo.Context) error {
	pid := strings.TrimSpace(c.QueryParam("project_id"))
	sites, err := h.repo.ContractSitesOfProject(pid)
	if err != nil {
		return err
	}
	var visible []repository.ContractSiteRow
	for _, s := range sites {
		if repository.VisibleInOrg(s.OrgID, currentOrg(c)) {
			visible = append(visible, s)
		}
	}
	return c.Render(http.StatusOK, "maintenance/project_contracts.html", map[string]interface{}{
		"Title": "사이트 계약 정보", "Active": NavMaintenance, "ProjectID": pid,
		"ProjectName": h.repo.ProjectName(pid), "Sites": visible,
	})
}

// commaAmount 금액을 천 단위 쉼표로 보여 준다.
func commaAmount(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
