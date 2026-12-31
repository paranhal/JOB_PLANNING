package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/siteimport"
)

// 95-294 §6.1 전년 사업에서 점검 사이트 가져오기.

// importScope 대상 조직과 연도. 로그인 조직 밖은 거부한다.
func importScope(c echo.Context) (string, int, error) {
	org := strings.TrimSpace(firstNonEmpty(c.FormValue("org"), c.QueryParam("org")))
	if cur := strings.TrimSpace(currentOrg(c)); cur != "" && cur != repository.OrgAll {
		if org != "" && org != cur {
			return "", 0, echo.ErrForbidden
		}
		org = cur
	}
	if org == "" || org == repository.OrgAll {
		return "", 0, echo.NewHTTPError(http.StatusBadRequest, "조직을 선택하세요")
	}
	year, _ := strconv.Atoi(firstNonEmpty(c.FormValue("year"), c.QueryParam("year")))
	if msg := planYearOutOfRange(year); msg != "" {
		return "", 0, echo.NewHTTPError(http.StatusBadRequest, msg)
	}
	return org, year, nil
}

type importSourceView struct {
	siteimport.Source
	Picked  bool
	Dest    string // 사업 ID 또는 "new"
	NewName string
}

func (v importSourceView) DestLabel(projects []repository.YearProject) string {
	for _, p := range projects {
		if p.ID == v.Dest {
			return p.Name
		}
	}
	return v.NewName
}

// importSources 1단계 선택값. 대상 사업은 기존 그 해 사업 또는 새 사업.
func (h *MaintenanceHandler) importSources(c echo.Context, org string, year int) ([]importSourceView, []repository.YearProject, error) {
	sources, err := siteimport.Sources(h.repo, org, year-1)
	if err != nil {
		return nil, nil, err
	}
	projects := h.repo.ProjectsOfYear(org, year)
	_ = c.Request().ParseForm()
	picked := map[string]bool{}
	for _, id := range c.Request().Form["src"] {
		picked[id] = true
	}
	get := func(k string) string { return strings.TrimSpace(c.Request().Form.Get(k)) }
	var out []importSourceView
	for _, s := range sources {
		v := importSourceView{Source: s, Picked: picked[s.ID], Dest: get("dest_" + s.ID), NewName: get("name_" + s.ID)}
		if v.NewName == "" {
			base := s.Name
			if s.ID == siteimport.Unassigned {
				base = "정기점검"
			}
			v.NewName = siteimport.SuggestName(base, year-1)
		}
		if v.Dest == "" {
			v.Dest = "new"
			for _, p := range projects {
				if p.Name == v.NewName {
					v.Dest = p.ID
				}
			}
		}
		out = append(out, v)
	}
	return out, projects, nil
}

// importCandidates 고른 원본의 후보. 화면과 적용이 같은 계산을 쓴다.
func (h *MaintenanceHandler) importCandidates(org string, year int, sources []importSourceView) ([]siteimport.Candidate, error) {
	var ids []string
	dest := map[string]string{}
	for _, s := range sources {
		if !s.Picked {
			continue
		}
		ids = append(ids, s.ID)
		if s.Dest != "new" {
			dest[s.ID] = s.Dest
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return siteimport.Preview(h.repo, org, year-1, ids, dest)
}

func (h *MaintenanceHandler) SiteImportPage(c echo.Context) error {
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	sources, projects, err := h.importSources(c, org, year)
	if err != nil {
		return err
	}
	cands, err := h.importCandidates(org, year, sources)
	if err != nil {
		return err
	}
	label := map[string]string{}
	var dests []importSourceView
	for _, s := range sources {
		if s.Picked {
			label[s.ID] = s.DestLabel(projects)
			dests = append(dests, s)
		}
	}
	var rows []PickRow
	for _, cd := range cands {
		row := PickRow{Key: cd.Key, Checked: cd.Checked, Disabled: cd.Disabled, Group: label[cd.SourceProject],
			Cells: []string{cd.Name, cd.Region, strings.Join(cd.Products, ", "), model.InspectionCycleLabel(cd.Cycle), cd.PrevAssignee, cd.Status, label[cd.SourceProject]}}
		if cd.SiteID != "" {
			row.Link = "/maintenance/contracts/" + url.PathEscape(cd.SiteID)
		}
		rows = append(rows, row)
	}
	planID := ""
	if plan, _ := h.repo.GetPlanByYearInOrg(org, year); plan != nil {
		planID = plan.PlanID
	}
	return c.Render(http.StatusOK, "maintenance/site_import.html", map[string]interface{}{
		"Title": "점검 사이트 가져오기", "Active": NavMaintenance,
		"Org": org, "Year": year, "FromYear": year - 1, "PlanID": planID,
		"Sources": sources, "Projects": projects, "Dests": dests, "Rows": rows,
		"Products": h.importProductNames(org), "Batches": h.repo.ListImportBatches(org),
		"CanEdit": canEditMaintenanceSchedule(c), "FlashOK": c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
	})
}

func (h *MaintenanceHandler) importProductNames(org string) []string {
	list, _ := h.repo.ListInspectionProducts(org, false)
	var out []string
	for _, p := range list {
		out = append(out, p.Name)
	}
	if len(out) == 0 {
		out = []string{"KLAS", "앤로보틱스"}
	}
	return out
}

func importRedirect(c echo.Context, path, org string, year int, key, msg string) error {
	q := url.Values{"org": {org}, "year": {strconv.Itoa(year)}, key: {msg}}
	return c.Redirect(http.StatusSeeOther, path+"?"+q.Encode())
}

func importSummary(res repository.SiteImportResult) string {
	msg := fmt.Sprintf("점검 사이트 %d곳을 등록했습니다", res.Added)
	if len(res.Projects) > 0 {
		msg += fmt.Sprintf(" · 새 사업 %d건", len(res.Projects))
	}
	if n := len(res.Skipped); n > 0 {
		var parts []string
		for i, s := range res.Skipped {
			if i == 5 {
				parts = append(parts, fmt.Sprintf("외 %d건", n-5))
				break
			}
			parts = append(parts, s.Label+" — "+s.Reason)
		}
		msg += fmt.Sprintf(" · 건너뜀 %d건 (%s)", n, strings.Join(parts, ", "))
	}
	return msg
}

// SiteImportApply 화면에서 받은 키는 서버가 다시 계산한 후보 안에서만 쓴다. 방문은 만들지 않는다.
func (h *MaintenanceHandler) SiteImportApply(c echo.Context) error {
	if !canEditMaintenanceSchedule(c) {
		return echo.ErrForbidden
	}
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	sources, _, err := h.importSources(c, org, year)
	if err != nil {
		return err
	}
	cands, err := h.importCandidates(org, year, sources)
	if err != nil {
		return err
	}
	plan := repository.SiteImportPlan{OrgID: org, Year: year, Source: "prev_year", Actor: currentUserDisplayName(c),
		NewProjects: map[string]repository.SiteImportNewProject{}}
	destKey := map[string]string{}
	for _, s := range sources {
		if !s.Picked {
			continue
		}
		destKey[s.ID] = s.Dest
		if s.Dest == "new" {
			key := "new:" + s.ID
			destKey[s.ID] = key
			np := repository.SiteImportNewProject{Name: s.NewName}
			if s.ID != siteimport.Unassigned {
				np.TemplateID = s.ID
			}
			plan.NewProjects[key] = np
		}
	}
	form := c.Request().PostForm
	picked := map[string]bool{}
	for _, k := range form["site"] {
		picked[k] = true
	}
	for _, cd := range cands {
		if !picked[cd.Key] || cd.Disabled {
			continue
		}
		plan.Rows = append(plan.Rows, repository.SiteImportRow{DestProject: destKey[cd.SourceProject], CustomerID: cd.CustomerID,
			Products: cd.Products, Cycle: cd.Cycle, Label: cd.Name})
	}
	// 「+ 신규 사이트」: 기존 고객을 고르거나, 없으면 이름으로 등록한다.
	cid := strings.TrimSpace(form.Get("new_customer_id"))
	name := strings.TrimSpace(form.Get("new_name"))
	if cid != "" || name != "" {
		key, ok := destKey[form.Get("new_dest")]
		if !ok {
			return importRedirect(c, "/maintenance/import", org, year, "err", "신규 사이트의 대상 사업을 고르세요")
		}
		if len(form["new_product"]) == 0 {
			return importRedirect(c, "/maintenance/import", org, year, "err", "신규 사이트의 점검대상을 고르세요")
		}
		row := repository.SiteImportRow{DestProject: key, CustomerID: cid, Products: form["new_product"],
			Cycle: form.Get("new_cycle"), OverwriteCycle: true, Label: firstNonEmpty(name, "신규 사이트")}
		if cid == "" {
			if m, _ := h.repo.MatchImportSites(org, []string{name}); len(m[name]) > 0 {
				return importRedirect(c, "/maintenance/import", org, year, "err", "같은 이름의 고객이 있습니다. 목록에서 골라 주세요: "+name)
			}
			sido := strings.TrimSpace(form.Get("new_sido"))
			if sido == "" {
				return importRedirect(c, "/maintenance/import", org, year, "err", "새 고객의 시·도를 입력하세요")
			}
			row.NewCustomer = &repository.SiteImportNewCustomer{Name: name, Sido: sido}
		}
		plan.Rows = append(plan.Rows, row)
	}
	res, err := h.repo.ApplySiteImport(plan)
	if err != nil {
		return importRedirect(c, "/maintenance/import", org, year, "err", err.Error())
	}
	return importRedirect(c, "/maintenance/import", org, year, "ok", importSummary(res))
}
