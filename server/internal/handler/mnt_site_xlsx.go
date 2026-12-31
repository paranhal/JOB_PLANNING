package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service/xlsximport"
)

// 95-294 §6.3 엑셀로 점검 사이트 등록. 올린 파일은 저장하지 않고, 미리보기 값을 다시 보내 적용한다.

var siteCycleCodes = []struct{ Label, Key string }{
	{"월", "monthly"}, {"홀수격월", "odd_bimonthly"}, {"짝수격월", "even_bimonthly"},
	{"분기", "quarterly"}, {"반기", "semi"}, {"년1회", "yearly"},
}

func siteCycleKey(label string) string {
	v := strings.ReplaceAll(strings.TrimSpace(label), " ", "")
	if v == "매월" {
		v = "월"
	}
	for _, c := range siteCycleCodes {
		if v == c.Label {
			return c.Key
		}
	}
	return ""
}

func splitProducts(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '/' || r == '·' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseAmount(s string) (int64, error) {
	s = strings.NewReplacer(",", "", "원", "", " ", "").Replace(s)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("숫자로 입력하세요")
	}
	return n, nil
}

func checkDate(s string) error {
	_, err := model.ParseAppDate(s)
	if err != nil {
		return fmt.Errorf("날짜 형식(2027-01-01)을 확인하세요")
	}
	return nil
}

func (h *MaintenanceHandler) siteColumns(org string) ([]xlsximport.ColumnSpec, []xlsximport.CodeList, map[string]string) {
	products := h.importProductNames(org)
	users := map[string]string{}
	var userNames []string
	if h.userRepo != nil {
		list, _ := h.userRepo.ListAssignable(org)
		for _, u := range list {
			if n := strings.TrimSpace(u.FullName); n != "" {
				users[n] = u.UserID
				userNames = append(userNames, n)
			}
		}
	}
	var cycles []string
	for _, c := range siteCycleCodes {
		cycles = append(cycles, c.Label)
	}
	known := map[string]bool{}
	for _, p := range products {
		known[p] = true
	}
	specs := []xlsximport.ColumnSpec{
		{Key: "name", Header: "사이트명", Required: true, Example: "가나도서관", Help: "고객 이름과 같으면 그 고객으로 연결합니다"},
		{Key: "sido", Header: "시·도", Required: true, Example: "세종"},
		{Key: "product", Header: "점검대상", Required: true, Example: products[0], Help: "여러 개면 쉼표로 구분", Validate: func(v string) error {
			for _, p := range splitProducts(v) {
				if !known[p] {
					return fmt.Errorf("「%s」은(는) 코드목록에 없습니다", p)
				}
			}
			return nil
		}},
		{Key: "cycle", Header: "점검주기", Required: true, Example: "월", Validate: func(v string) error {
			if siteCycleKey(v) == "" {
				return fmt.Errorf("코드목록의 값을 쓰세요")
			}
			return nil
		}},
		{Key: "sigungu", Header: "시·군·구"},
		{Key: "org_code", Header: "기관코드"},
		{Key: "address", Header: "주소"},
		{Key: "assignee", Header: "기본 담당자", Help: "기본 담당자가 없는 사이트에만 넣습니다", Validate: func(v string) error {
			if users[v] == "" {
				return fmt.Errorf("담당자를 찾을 수 없습니다")
			}
			return nil
		}},
		{Key: "contact_name", Header: "현장 담당자"},
		{Key: "contact_phone", Header: "연락처"},
		{Key: "contract_no", Header: "계약번호"},
		{Key: "start", Header: "계약시작일", Example: "2027-01-01", Validate: checkDate},
		{Key: "end", Header: "계약종료일", Example: "2027-12-31", Validate: checkDate},
		{Key: "amount", Header: "계약금액", Example: "1,200,000", Validate: func(v string) error { _, err := parseAmount(v); return err }},
		{Key: "vat", Header: "부가세 포함", Example: "예", Help: "예 / 아니오"},
		{Key: "note", Header: "비고"},
	}
	codes := []xlsximport.CodeList{{Title: "점검대상", Values: products}, {Title: "점검주기", Values: cycles},
		{Title: "시·도", Values: []string{"서울", "부산", "대구", "인천", "광주", "대전", "울산", "세종", "경기", "강원", "충북", "충남", "전북", "전남", "경북", "경남", "제주"}},
		{Title: "기본 담당자", Values: userNames}}
	return specs, codes, users
}

func siteRowErrors(values map[string]string, specs []xlsximport.ColumnSpec) []string {
	errs := xlsximport.Check(values, specs)
	s, e := values["start"], values["end"]
	if s != "" && e != "" {
		sv, err1 := model.ParseAppDate(s)
		ev, err2 := model.ParseAppDate(e)
		if err1 == nil && err2 == nil && ev < sv {
			errs = append(errs, "계약종료일이 시작일보다 빠릅니다")
		}
	}
	return errs
}

func sendXlsx(c echo.Context, name string, body []byte) error {
	c.Response().Header().Set(echo.HeaderContentDisposition, "attachment; filename*=UTF-8''"+url.PathEscape(name))
	return c.Blob(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", body)
}

func (h *MaintenanceHandler) SiteImportTemplate(c echo.Context) error {
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	specs, codes, _ := h.siteColumns(org)
	body, err := xlsximport.Template(specs, codes)
	if err != nil {
		return err
	}
	return sendXlsx(c, fmt.Sprintf("점검사이트_등록양식_%d.xlsx", year), body)
}

func (h *MaintenanceHandler) xlsxPage(c echo.Context, org string, year int, extra map[string]interface{}) error {
	projects := h.repo.ProjectsOfYear(org, year)
	data := map[string]interface{}{
		"Title": "엑셀로 점검 사이트 등록", "Active": NavMaintenance, "Org": org, "Year": year, "Projects": projects,
		"Dest": "new", "NewName": fmt.Sprintf("%d년 정기점검", year), "CanEdit": canEditMaintenanceSchedule(c),
		"FlashErr": c.QueryParam("err"),
	}
	for k, v := range extra {
		data[k] = v
	}
	return c.Render(http.StatusOK, "maintenance/site_import_xlsx.html", data)
}

func (h *MaintenanceHandler) SiteImportXlsxPage(c echo.Context) error {
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	return h.xlsxPage(c, org, year, nil)
}

type xlsxEval struct {
	row     xlsximport.Row
	matches []repository.CustomerOption
	cycle   string // 지금 설정된 주기(다를 때만)
}

func (h *MaintenanceHandler) evalSiteRows(org string, specs []xlsximport.ColumnSpec, rows []xlsximport.Row) ([]xlsxEval, error) {
	var names []string
	for i := range rows {
		rows[i].Errors = siteRowErrors(rows[i].Values, specs)
		names = append(names, rows[i].Values["name"])
	}
	matches, err := h.repo.MatchImportSites(org, names)
	if err != nil {
		return nil, err
	}
	cfgs, err := h.repo.ListSiteConfigs()
	if err != nil {
		return nil, err
	}
	cycles := map[string]string{}
	for _, cfg := range repository.FilterSiteConfigsByOrg(cfgs, org) {
		cycles[cfg.CustomerID] = firstNonEmpty(cfg.InspectionCycle, "monthly")
	}
	var out []xlsxEval
	for _, r := range rows {
		ev := xlsxEval{row: r, matches: matches[r.Values["name"]]}
		if len(ev.matches) == 1 {
			if cur := cycles[ev.matches[0].ID]; cur != "" && siteCycleKey(r.Values["cycle"]) != "" && cur != siteCycleKey(r.Values["cycle"]) {
				ev.cycle = cur
			}
		}
		out = append(out, ev)
	}
	return out, nil
}

// SiteImportXlsxPreview 업로드 → 미리보기. 아무것도 저장하지 않는다.
func (h *MaintenanceHandler) SiteImportXlsxPreview(c echo.Context) error {
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	fail := func(msg string) error {
		return importRedirect(c, "/maintenance/import/xlsx", org, year, "err", msg)
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return fail("엑셀 파일을 선택하세요")
	}
	if fh.Size > 5<<20 {
		return fail("5MB 이하 파일만 올릴 수 있습니다")
	}
	f, err := fh.Open()
	if err != nil {
		return fail("파일을 읽을 수 없습니다")
	}
	defer f.Close()
	specs, _, _ := h.siteColumns(org)
	rows, err := xlsximport.Parse(f, specs)
	if err != nil {
		return fail(err.Error())
	}
	if len(rows) == 0 {
		return fail("데이터 행이 없습니다")
	}
	evals, err := h.evalSiteRows(org, specs, rows)
	if err != nil {
		return err
	}
	var view []PickRow
	var errorLines []string
	for _, ev := range evals {
		r, v := ev.row, ev.row.Values
		key := strconv.Itoa(r.N)
		pr := PickRow{Key: key}
		state := ""
		switch {
		case len(r.Errors) > 0:
			state = strings.Join(r.Errors, ", ")
			errorLines = append(errorLines, fmt.Sprintf("%d행: %s", r.N, state))
			pr.Disabled = true
		case len(ev.matches) == 1:
			state, pr.Checked = "기존 고객 "+ev.matches[0].ID, true
			if ev.cycle != "" {
				state += " · 주기 다름(현재 " + model.InspectionCycleLabel(ev.cycle) + ")"
				pr.Flags = []PickFlag{{Name: "overwrite", Value: key, Label: "주기 덮어쓰기"}}
			}
		case len(ev.matches) > 1:
			state, pr.Checked = "같은 이름 고객이 여러 곳 — 고르세요", true
			pr.SelectName = "cust_" + key
			for _, m := range ev.matches {
				pr.Options = append(pr.Options, PickOption{Value: m.ID, Label: m.ID + " " + m.Region})
			}
		default:
			state, pr.Checked = "고객 없음", true
			pr.Flags = []PickFlag{{Name: "create", Value: key, Label: "신규 등록"}}
		}
		pr.Cells = []string{key + "행", v["name"], strings.TrimSpace(v["sido"] + " " + v["sigungu"]), v["product"], v["cycle"], state}
		view = append(view, pr)
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return h.xlsxPage(c, org, year, map[string]interface{}{
		"Rows": view, "Payload": string(payload), "ErrorLines": errorLines, "FileName": fh.Filename,
		"Dest": firstNonEmpty(c.FormValue("dest"), "new"), "NewName": firstNonEmpty(strings.TrimSpace(c.FormValue("new_name")), fmt.Sprintf("%d년 정기점검", year)),
	})
}

func decodeSiteRows(c echo.Context) ([]xlsximport.Row, error) {
	var rows []xlsximport.Row
	raw := c.FormValue("payload")
	if len(raw) > 4<<20 || json.Unmarshal([]byte(raw), &rows) != nil || len(rows) == 0 || len(rows) > xlsximport.MaxRows {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "미리보기부터 다시 하세요")
	}
	return rows, nil
}

func (h *MaintenanceHandler) SiteImportXlsxErrors(c echo.Context) error {
	org, _, err := importScope(c)
	if err != nil {
		return err
	}
	rows, err := decodeSiteRows(c)
	if err != nil {
		return err
	}
	specs, _, _ := h.siteColumns(org)
	for i := range rows {
		rows[i].Errors = siteRowErrors(rows[i].Values, specs)
	}
	body, err := xlsximport.ErrorFile(specs, rows)
	if err != nil {
		return err
	}
	return sendXlsx(c, "점검사이트_오류행.xlsx", body)
}

func (h *MaintenanceHandler) SiteImportXlsxApply(c echo.Context) error {
	if !canEditMaintenanceSchedule(c) {
		return echo.ErrForbidden
	}
	org, year, err := importScope(c)
	if err != nil {
		return err
	}
	rows, err := decodeSiteRows(c)
	if err != nil {
		return err
	}
	specs, _, users := h.siteColumns(org)
	evals, err := h.evalSiteRows(org, specs, rows)
	if err != nil {
		return err
	}
	_ = c.Request().ParseForm()
	form := c.Request().PostForm
	set := func(k string) map[string]bool {
		m := map[string]bool{}
		for _, v := range form[k] {
			m[v] = true
		}
		return m
	}
	picked, create, overwrite := set("row"), set("create"), set("overwrite")
	plan := repository.SiteImportPlan{OrgID: org, Year: year, Source: "excel", FileName: form.Get("file_name"),
		Actor: currentUserDisplayName(c), NewProjects: map[string]repository.SiteImportNewProject{}}
	dest := firstNonEmpty(form.Get("dest"), "new")
	if dest == "new" {
		plan.NewProjects[dest] = repository.SiteImportNewProject{Name: form.Get("new_name")}
	}
	var pre []repository.SiteImportSkip
	for _, ev := range evals {
		key, v := strconv.Itoa(ev.row.N), ev.row.Values
		if !picked[key] || len(ev.row.Errors) > 0 {
			continue
		}
		label := key + "행 " + v["name"]
		row := repository.SiteImportRow{DestProject: dest, Products: splitProducts(v["product"]), Cycle: siteCycleKey(v["cycle"]),
			OverwriteCycle: overwrite[key], DefaultUserID: users[v["assignee"]], Label: label,
			ContactNote: strings.TrimSpace(v["contact_name"] + " " + v["contact_phone"])}
		row.Contract = repository.SiteImportContract{ContractNo: v["contract_no"], Note: v["note"]}
		if v["start"] != "" {
			row.Contract.StartDate, _ = model.ParseAppDate(v["start"])
		}
		if v["end"] != "" {
			row.Contract.EndDate, _ = model.ParseAppDate(v["end"])
		}
		row.Contract.Amount, _ = parseAmount(v["amount"])
		switch v["vat"] {
		case "예", "Y", "y", "포함", "O", "o":
			row.Contract.VatIncluded = true
		}
		if !row.Contract.Empty() {
			row.Contract.ContactName, row.Contract.ContactPhone = v["contact_name"], v["contact_phone"]
		}
		switch {
		case len(ev.matches) == 1:
			row.CustomerID = ev.matches[0].ID
		case len(ev.matches) > 1:
			want := form.Get("cust_" + key)
			for _, m := range ev.matches {
				if m.ID == want {
					row.CustomerID = m.ID
				}
			}
			if row.CustomerID == "" {
				pre = append(pre, repository.SiteImportSkip{Label: label, Reason: "고객을 고르지 않았습니다"})
				continue
			}
		case create[key]:
			row.NewCustomer = &repository.SiteImportNewCustomer{Name: v["name"], Sido: v["sido"], Sigungu: v["sigungu"],
				OrgCode: v["org_code"], Address: v["address"], Phone: v["contact_phone"]}
		default:
			pre = append(pre, repository.SiteImportSkip{Label: label, Reason: "고객이 없고 「신규 등록」을 고르지 않았습니다"})
			continue
		}
		plan.Rows = append(plan.Rows, row)
	}
	var res repository.SiteImportResult
	if len(plan.Rows) > 0 {
		res, err = h.repo.ApplySiteImport(plan)
		if err != nil {
			return importRedirect(c, "/maintenance/import/xlsx", org, year, "err", err.Error())
		}
	}
	res.Skipped = append(pre, res.Skipped...)
	return importRedirect(c, "/maintenance/import", org, year, "ok", importSummary(res))
}
