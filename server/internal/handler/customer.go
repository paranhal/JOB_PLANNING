package handler

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/xuri/excelize/v2"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type CustomerHandler struct {
	repo        *repository.CustomerRepo
	assetRepo   *repository.AssetRepo
	contactRepo *repository.ContactRepo
	asRepo      *repository.ASRepo
	salesRepo   *repository.SalesRepo
}

// TabAssets HTMX: 고객별 설치자산 탭 부분 렌더링
func (h *CustomerHandler) TabAssets(c echo.Context) error {
	customerID := c.Param("id")
	assets, err := h.assetRepo.ListForTab(customerID)
	if err != nil {
		return err
	}
	return RenderPartial(c, "customer/tab_assets.html", map[string]interface{}{
		"Assets":     assets,
		"CustomerID": customerID,
		"CanWrite":   canWriteMaster(c),
	})
}

// TabContacts HTMX: 고객별 담당자 탭 부분 렌더링
func (h *CustomerHandler) TabContacts(c echo.Context) error {
	customerID := c.Param("id")
	contacts, err := h.contactRepo.ListByCustomer(customerID)
	if err != nil {
		return err
	}
	return RenderPartial(c, "customer/tab_contacts.html", map[string]interface{}{
		"Contacts":   contacts,
		"CustomerID": customerID,
		"CanWrite":   canCreateContacts(c) || canEditContacts(c),
	})
}

// TabAS HTMX: 고객별 AS 이력 탭 부분 렌더링
func (h *CustomerHandler) TabAS(c echo.Context) error {
	customerID := c.Param("id")
	items, err := h.asRepo.ListByCustomer(customerID)
	if err != nil {
		return err
	}
	return RenderPartial(c, "customer/tab_as.html", map[string]interface{}{
		"Items":      items,
		"CustomerID": customerID,
		"CanReceive": canReceiveAS(c),
	})
}

// List 고객 목록
func (h *CustomerHandler) List(c echo.Context) error {
	if err := requireInternalStaff(c); err != nil {
		return err
	}
	search := c.QueryParam("search")
	category := c.QueryParam("category")
	industry := c.QueryParam("industry")
	partyKind := c.QueryParam("party_kind")
	sort := c.QueryParam("sort")
	dir := c.QueryParam("dir")
	if dir != "asc" && dir != "desc" {
		dir = "asc"
	}
	page, _ := strconv.Atoi(c.QueryParam("page"))
	if page < 1 {
		page = 1
	}
	pageSize := 20
	reviewOnly := c.QueryParam("review") == "1"
	provisionalOnly := c.QueryParam("provisional") == "1"

	items, total, err := h.repo.List(currentOrg(c), search, category, industry, sort, dir, page, pageSize, reviewOnly, partyKind, provisionalOnly)
	if err != nil {
		return err
	}
	salesView := c.QueryParam("view") == "sales"
	if salesView && h.salesRepo != nil {
		if err := h.salesRepo.FillCustomerSalesView(items); err != nil {
			return err
		}
	}

	cats, noneCount, err := h.repo.ListCategories()
	if err != nil {
		return err
	}
	industries, err := h.repo.ListIndustries()
	if err != nil {
		return err
	}
	exportRegions, _ := h.repo.ListExportRegions()
	exportSites, _ := h.repo.ListAll()

	totalPages := (total + pageSize - 1) / pageSize

	// 컬럼 정렬 토글 링크용
	nextDir := func(col string) string {
		if sort == col && dir == "asc" {
			return "desc"
		}
		return "asc"
	}

	title := "고객현황"
	if provisionalOnly {
		title = "미확정 기관"
	}
	salesQ := ""
	if salesView {
		title = "고객·파트너"
		salesQ = "&view=sales"
	}
	return c.Render(http.StatusOK, "customer/list.html", map[string]interface{}{
		"Title":         title,
		"Active":        NavCustomers,
		"SalesView":     salesView,
		"SalesQ":        salesQ,
		"Items":         items,
		"Total":         total,
		"Page":          page,
		"PageSize":      pageSize,
		"TotalPages":    totalPages,
		"Search":        search,
		"Category":      category,
		"Categories":    cats,
		"NoneCount":     noneCount,
		"Industry":      industry,
		"PartyKind":     partyKind,
		"Industries":    industries,
		"Sort":          sort,
		"Dir":           dir,
		"SortDirID":     nextDir("customer_id"),
		"SortDirOrg":    nextDir("org_name"),
		"SortDirParent": nextDir("parent"),
		"SortDirInd":    nextDir("industry"),
		"SortDirPhone":  nextDir("phone"),
		"SortDirAst":    nextDir("assets"),
		"SortDirAS":     nextDir("as"),
		"SortDirStatus": nextDir("status"),
		"CanWrite":      canWriteMaster(c),
		"CanDeactivate": canDeactivateCustomer(c),
		"ExportRegions": exportRegions,
		"ExportSites":   exportSites,
		"ExportRegion":  "",
		"ExportSite":    "",
		"ReviewOnly":       reviewOnly,
		"ReviewCount":      h.repo.CountNeedsReview(),
		"ProvisionalOnly":  provisionalOnly,
		"ProvisionalCount": h.repo.CountProvisional(),
		"ParentGroups":  model.GroupCustomersByParent(items),
	})
}

// ExportExcel 고객현황 엑셀 (지역·사이트명 콤보 + 목록 필터 반영)
func (h *CustomerHandler) ExportExcel(c echo.Context) error {
	if err := requireInternalStaff(c); err != nil {
		return err
	}
	search := c.QueryParam("search")
	category := c.QueryParam("category")
	industry := c.QueryParam("industry")
	sort := c.QueryParam("sort")
	dir := c.QueryParam("dir")
	region := strings.TrimSpace(c.QueryParam("region"))
	siteID := strings.TrimSpace(c.QueryParam("site"))
	if dir != "asc" && dir != "desc" {
		dir = "asc"
	}
	items, err := h.repo.ListExport(currentOrg(c), search, category, industry, sort, dir, region, siteID)
	if err != nil {
		return err
	}
	custIDs := make([]string, 0, len(items))
	for _, it := range items {
		custIDs = append(custIDs, it.CustomerID)
	}
	maintRows, err := h.assetRepo.ListMaintExport(custIDs)
	if err != nil {
		return err
	}
	f, err := buildCustomerExcelWorkbook(items, maintRows)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	buf, err := f.WriteToBuffer()
	if err != nil {
		return err
	}
	return writeExcelDownload(c, buf.Bytes(), "customers")
}

func buildCustomerExcelWorkbook(items []model.CustomerListItem, maintRows []model.Asset) (*excelize.File, error) {
	f := excelize.NewFile()
	sheet := f.GetSheetName(0)
	if sheet == "" {
		sheet = "Sheet1"
	}
	if err := f.SetSheetName(sheet, "Customers"); err != nil {
		return nil, err
	}
	sheet = "Customers"

	contractByCust := map[string]string{}
	for _, a := range maintRows {
		label := excelMaintContractLabel(a.MaintContractType)
		if label == "" {
			continue
		}
		prev := contractByCust[a.CustomerID]
		if prev == "" {
			contractByCust[a.CustomerID] = label
			continue
		}
		if !strings.Contains(prev, label) {
			contractByCust[a.CustomerID] = prev + ", " + label
		}
	}

	headers := []interface{}{
		"고객ID", "기관명", "공식명칭", "상위기관", "지역", "업종",
		"대표전화", "자산수", "AS수", "유지보수계약", "상태",
	}
	hdrStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{
			Bold: true, Family: "맑은 고딕", Size: 11,
			Color: "FFFFFF",
		},
		Fill: excelize.Fill{
			Type: "pattern", Color: []string{"2F5496"}, Pattern: 1,
		},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	if err != nil {
		return nil, err
	}
	if err := f.SetSheetRow(sheet, "A1", &headers); err != nil {
		return nil, err
	}
	if err := f.SetCellStyle(sheet, "A1", "K1", hdrStyle); err != nil {
		return nil, err
	}
	if err := f.SetRowHeight(sheet, 1, 30); err != nil {
		return nil, err
	}

	for r, it := range items {
		status := "비활성"
		if it.IsActive {
			status = "활성"
		}
		region := repository.ExtractKoreaRegion(it.AddrSido)
		if region == "" {
			region = repository.ExtractKoreaRegion(it.Address)
		}
		if region == "" {
			region = repository.ExtractKoreaRegion(it.SiteRegion)
		}
		if region == "" {
			region = strings.TrimSpace(it.SiteRegion)
		}
		row := []interface{}{
			it.CustomerID, it.OrgName, it.OfficialName, it.ParentOrgName, region, it.Industry,
			it.MainPhone, it.AssetCount, it.AsCount, contractByCust[it.CustomerID], status,
		}
		cell := fmt.Sprintf("A%d", r+2)
		if err := f.SetSheetRow(sheet, cell, &row); err != nil {
			return nil, err
		}
	}
	widths := []float64{22, 28, 28, 22, 10, 12, 14, 8, 8, 16, 8}
	for i, w := range widths {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(sheet, col, col, w)
	}

	if err := fillCustomerMaintSheet(f, hdrStyle, maintRows); err != nil {
		return nil, err
	}
	return f, nil
}

func fillCustomerMaintSheet(f *excelize.File, hdrStyle int, rows []model.Asset) error {
	const sheet = "유지보수계약"
	idx, err := f.NewSheet(sheet)
	if err != nil {
		return err
	}
	_ = idx

	headers := []interface{}{
		"고객ID", "기관명", "제품명", "제품구분", "모델명", "시리얼", "설치일",
		"설치위치", "계약구분", "점검주기", "계약시작", "계약종료", "청구처", "청구주기", "비고",
	}
	if err := f.SetSheetRow(sheet, "A1", &headers); err != nil {
		return err
	}
	lastCol, _ := excelize.ColumnNumberToName(len(headers))
	if err := f.SetCellStyle(sheet, "A1", lastCol+"1", hdrStyle); err != nil {
		return err
	}
	_ = f.SetRowHeight(sheet, 1, 30)

	for i, a := range rows {
		loc := strings.TrimSpace(a.InstallLocation)
		if loc == "" {
			loc = strings.TrimSpace(strings.Join([]string{a.BuildingName, a.FloorName, a.RoomName}, " "))
		}
		row := []interface{}{
			a.CustomerID, a.OrgName, a.ProductName, a.ProductType, a.ModelName, a.SerialNumber, a.InstallDate,
			loc,
			excelMaintContractLabel(a.MaintContractType),
			excelMaintCycleLabel(a.MaintCycle),
			a.MaintStartDate, a.MaintEndDate,
			a.MaintBillingParty,
			excelMaintBillingCycleLabel(a.MaintBillingCycle),
			a.Notes,
		}
		if err := f.SetSheetRow(sheet, fmt.Sprintf("A%d", i+2), &row); err != nil {
			return err
		}
	}
	widths := []float64{22, 28, 22, 12, 16, 16, 12, 22, 10, 12, 12, 12, 14, 12, 30}
	for i, w := range widths {
		col, _ := excelize.ColumnNumberToName(i + 1)
		_ = f.SetColWidth(sheet, col, col, w)
	}
	return nil
}

func excelMaintContractLabel(s string) string {
	switch s {
	case "paid":
		return "유상"
	case "free":
		return "무상"
	case "call":
		return "CALL"
	case "none":
		return "미계약"
	default:
		return strings.TrimSpace(s)
	}
}

func excelMaintCycleLabel(s string) string {
	return model.MaintCycleDisplayLabel(s)
}

func excelMaintBillingCycleLabel(s string) string {
	switch s {
	case "monthly":
		return "월"
	case "quarterly":
		return "분기"
	case "semi":
		return "반기"
	case "odd_bimonthly":
		return "홀수격월"
	case "even_bimonthly":
		return "짝수격월"
	case "custom":
		return "직접입력"
	default:
		return strings.TrimSpace(s)
	}
}

// SearchJSON 품목 제조사·공급사 고르기용. GET /customers/search?q= — Lookup 어댑터.
func (h *CustomerHandler) SearchJSON(c echo.Context) error {
	if !canViewSales(c) && !canWriteMaster(c) {
		return echo.ErrForbidden
	}
	opts, _, err := h.repo.Lookup(repository.CustomerQuery{
		Scope: repository.ScopeParty,
		Q:     strings.TrimSpace(c.QueryParam("q")),
		Limit: 20,
	})
	if err != nil {
		return err
	}
	out := make([]map[string]interface{}, 0, len(opts))
	for _, it := range opts {
		out = append(out, map[string]interface{}{
			"customer_id": it.ID,
			"org_name":    it.Name,
			"party_kind":  it.PartyKind,
		})
	}
	return c.JSON(http.StatusOK, out)
}

// CreateNameJSON 견적 수신처 등에서 이름만으로 거래처를 만든다. §49.2
func (h *CustomerHandler) CreateNameJSON(c echo.Context) error {
	if !canWriteSales(c) && !canWriteMaster(c) {
		return echo.ErrForbidden
	}
	name := strings.TrimSpace(c.FormValue("name"))
	if name == "" {
		name = strings.TrimSpace(c.QueryParam("name"))
	}
	kind := model.PartyKindCustomer
	if strings.TrimSpace(c.FormValue("party_kind")) != "" {
		kind = model.NormalizePartyKind(c.FormValue("party_kind"))
	}
	confirm := c.FormValue("confirm") == "1"
	exist, err := h.repo.FindByExactOrgName(name)
	if err != nil {
		return err
	}
	if exist != nil && !confirm {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok": true, "existed": true, "ask_confirm": true,
			"prompt":   "같은 이름의 거래처가 있습니다 — 이것을 쓰시겠습니까?",
			"customer": customerBrief(exist),
		})
	}
	if exist != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok": true, "existed": true, "customer": customerBrief(exist),
		})
	}
	created, _, err := h.repo.CreatePartyNameOnly(name, kind)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"ok": true, "existed": false, "created": true, "customer": customerBrief(created),
	})
}

func (h *CustomerHandler) renderCustomerForm(c echo.Context, isNew bool, cust *model.Customer, errMsg string, dups []model.Customer) error {
	if cust == nil {
		cust = &model.Customer{IsActive: true}
	}
	customers, _ := h.repo.ListAll()
	title := "고객 수정"
	if isNew {
		title = "고객 등록"
	}
	return c.Render(http.StatusOK, "customer/form.html", map[string]interface{}{
		"Title":        title,
		"Active":       NavCustomers,
		"Customer":     cust,
		"Customers":    customers,
		"IsNew":        isNew,
		"SidoOptions":  model.KoreaSidoOptions,
		"ShowOrgPick":  showInsertOrgPick(c),
		"InsertOrgs":   insertOrgChoices(c),
		"FormOrgID":    strings.TrimSpace(cust.OrgID),
		"Err":          errMsg,
		"DupCustomers": dups,
	})
}

// New 고객 등록 폼
func (h *CustomerHandler) New(c echo.Context) error {
	if err := requireInternalStaff(c); err != nil {
		return err
	}
	return h.renderCustomerForm(c, true, &model.Customer{IsActive: true}, "", nil)
}

// Create 고객 등록 처리
func (h *CustomerHandler) Create(c echo.Context) error {
	cust, err := bindCustomer(c)
	if err != nil {
		log.Printf("customer create org: %v", err)
		return h.renderCustomerForm(c, true, cust, err.Error(), nil)
	}
	if c.FormValue("confirm_dup") != "1" {
		dups, derr := h.repo.ListActiveNameMatches(cust.OrgName, "")
		if derr != nil {
			return derr
		}
		if len(dups) > 0 {
			return h.renderCustomerForm(c, true, cust, "같은 이름의 고객이 있습니다. 링크를 확인한 뒤 「그래도 등록」을 눌러 주세요.", dups)
		}
	}
	if err := h.repo.Create(cust); err != nil {
		if errors.Is(err, repository.ErrEmptyOrgID) {
			log.Printf("customer create org empty: %v", err)
			return h.renderCustomerForm(c, true, cust, errNeedInsertOrg, nil)
		}
		return err
	}
	return c.Redirect(http.StatusSeeOther, "/customers")
}

// Show 고객 상세
func (h *CustomerHandler) Show(c echo.Context) error {
	if err := requireInternalStaff(c); err != nil {
		return err
	}
	id := c.Param("id")
	cust, err := h.repo.GetByID(id)
	if err != nil {
		return err
	}
	if cust == nil {
		return echo.ErrNotFound
	}
	mergeTargets := []model.CustomerListItem{}
	if cust.IsProvisional && canWriteMaster(c) {
		all, _, _ := h.repo.List(currentOrg(c), "", "", "", "org_name", "asc", 1, 200, false, "", false)
		for _, it := range all {
			if it.CustomerID == cust.CustomerID || it.IsProvisional || !it.IsActive {
				continue
			}
			mergeTargets = append(mergeTargets, it)
		}
	}
	return c.Render(http.StatusOK, "customer/show.html", map[string]interface{}{
		"Title":        cust.OrgName,
		"Active":       NavCustomers,
		"Customer":     cust,
		"CanWrite":      canWriteMaster(c),
		"CanDeactivate": canDeactivateCustomer(c),
		"CanReceive":   canReceiveAS(c),
		"MergeTargets": mergeTargets,
	})
}

func (h *CustomerHandler) Promote(c echo.Context) error {
	if !canWriteMaster(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	if err := h.repo.PromoteProvisional(id, ctxString(c, "user_name")); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, "/customers/"+id)
}

func (h *CustomerHandler) Merge(c echo.Context) error {
	if !canWriteMaster(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	toID := strings.TrimSpace(c.FormValue("to_customer_id"))
	if err := h.repo.MergeInto(id, toID, ctxString(c, "user_name")); err != nil {
		return c.Redirect(http.StatusSeeOther, "/customers/"+id+"?err="+url.QueryEscape(err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, "/customers/"+toID)
}

// ToggleReview 확인 필요 표식을 켜고 끈다. 수작업 보정이 끝난 기관을 목록에서 걸러내는 용도.
func (h *CustomerHandler) ToggleReview(c echo.Context) error {
	if !canWriteMaster(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	cust, err := h.repo.GetByID(id)
	if err != nil {
		return err
	}
	if cust == nil {
		return echo.ErrNotFound
	}
	on := c.FormValue("on") == "1"
	reason := strings.TrimSpace(c.FormValue("reason"))
	if on && reason == "" {
		reason = "수작업 확인 필요로 표시함"
	}
	if err := h.repo.SetNeedsReview(id, on, reason); err != nil {
		return err
	}
	back := strings.TrimSpace(c.FormValue("redirect"))
	if back == "" {
		back = "/customers/" + id
	}
	return c.Redirect(http.StatusSeeOther, back)
}

// Edit 고객 수정 폼
func (h *CustomerHandler) Edit(c echo.Context) error {
	id := c.Param("id")
	cust, err := h.repo.GetByID(id)
	if err != nil {
		return err
	}
	if cust == nil {
		return echo.ErrNotFound
	}
	return h.renderCustomerForm(c, false, cust, "", nil)
}

// Update 고객 수정 처리
func (h *CustomerHandler) Update(c echo.Context) error {
	cust := bindCustomerFields(c)
	cust.CustomerID = c.Param("id")
	if c.FormValue("confirm_dup") != "1" {
		dups, derr := h.repo.ListActiveNameMatches(cust.OrgName, cust.CustomerID)
		if derr != nil {
			return derr
		}
		if len(dups) > 0 {
			existing, _ := h.repo.GetByID(cust.CustomerID)
			if existing != nil {
				cust.OrgID = existing.OrgID
			}
			return h.renderCustomerForm(c, false, cust, "같은 이름의 고객이 있습니다. 링크를 확인한 뒤 「그래도 등록」을 눌러 주세요.", dups)
		}
	}
	if err := h.repo.Update(cust); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, "/customers/"+cust.CustomerID)
}

// Delete 고객 비활성화
func (h *CustomerHandler) Delete(c echo.Context) error {
	if !canDeactivateCustomer(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	asN, siteN, projectN := h.repo.CountCustomerRefs(id)
	if asN+siteN+projectN > 0 {
		log.Printf("customer deactivate refs as=%d sites=%d projects=%d id=%s", asN, siteN, projectN, id)
	}
	if err := h.repo.Delete(id); err != nil {
		return err
	}
	q := url.Values{}
	for _, k := range []string{"search", "category", "industry", "sort", "dir", "page"} {
		if v := strings.TrimSpace(c.FormValue(k)); v != "" {
			q.Set(k, v)
		}
	}
	redir := "/customers"
	if enc := q.Encode(); enc != "" {
		redir += "?" + enc
	}
	return c.Redirect(http.StatusSeeOther, redir)
}

func bindCustomerFields(c echo.Context) *model.Customer {
	return &model.Customer{
		OrgName:          c.FormValue("org_name"),
		OfficialName:     c.FormValue("official_name"),
		OrgEmail:         c.FormValue("org_email"),
		MainPhone:        c.FormValue("main_phone"),
		Website:          c.FormValue("website"),
		BusinessNumber:   c.FormValue("business_number"),
		Representative:   c.FormValue("representative"),
		Industry:         bindIndustries(c),
		HasParent:        c.FormValue("has_parent") == "1",
		ParentCustomerID: c.FormValue("parent_customer_id"),
		PostalCode:       strings.TrimSpace(c.FormValue("postal_code")),
		AddrSido:         strings.TrimSpace(c.FormValue("addr_sido")),
		AddrSigungu:      strings.TrimSpace(c.FormValue("addr_sigungu")),
		AddrDong:         strings.TrimSpace(c.FormValue("addr_dong")),
		AddressDetail:    strings.TrimSpace(c.FormValue("address_detail")),
		IsActive:         c.FormValue("is_active") != "0",
		Notes:            c.FormValue("notes"),
		PartyKind:        model.NormalizePartyKind(c.FormValue("party_kind")),
	}
}

func bindCustomer(c echo.Context) (*model.Customer, error) {
	cust := bindCustomerFields(c)
	org, err := resolveInsertOrg(c)
	if err != nil {
		if err.Error() == errNeedInsertOrg {
			cust.OrgID = model.OrgIDLibrary
			return cust, nil
		}
		cust.OrgID = strings.TrimSpace(c.FormValue("org_id"))
		return cust, err
	}
	cust.OrgID = org
	return cust, nil
}

// bindIndustries 95-219: 업종은 체크박스 값 여러 개(industry=도서관&industry=학교)로 온다. 고정 순서 쉼표 문자열로 저장하고,
// 옛 단일 값·쉼표 값도 같은 규칙으로 정리한다. 업종 필수 검사는 하지 않는다(현행 유지: 별표만 표시).
func bindIndustries(c echo.Context) string {
	_ = c.Request().ParseForm()
	return model.JoinIndustries(c.Request().Form["industry"])
}
