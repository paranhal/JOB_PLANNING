package handler

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type SalesHandler struct {
	repo         *repository.SalesRepo
	projectRepo  *repository.ProjectRepo
	wbRepo       *repository.WBRepo
	customerRepo *repository.CustomerRepo
	contactRepo  *repository.ContactRepo
	userRepo     *repository.UserRepo
	codeRepo     *repository.CodeRepo
	orgs         *repository.OrgRepo
	attach       *AttachmentHandler
	quoteRepo    *repository.QuoteRepo
	itemRepo     *repository.SalesItemRepo
	settings     *repository.SettingsRepo
	db           *sql.DB
}

func NewSalesHandler(
	repo *repository.SalesRepo,
	projectRepo *repository.ProjectRepo,
	wbRepo *repository.WBRepo,
	customerRepo *repository.CustomerRepo,
	contactRepo *repository.ContactRepo,
	userRepo *repository.UserRepo,
	codeRepo *repository.CodeRepo,
) *SalesHandler {
	return &SalesHandler{
		repo: repo, projectRepo: projectRepo, wbRepo: wbRepo, customerRepo: customerRepo,
		contactRepo: contactRepo, userRepo: userRepo, codeRepo: codeRepo,
	}
}

func (h *SalesHandler) List(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	f := salesListFilterFromRequest(c)
	applySalesListReadScope(c, &f)
	view := salesListView(c.QueryParam("display"), c.QueryParam("view"))
	items, err := h.repo.ListFilter(f)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].SalesID)
	}
	quotes, _ := h.repo.QuotesBySalesIDs(ids)
	model.ApplySalesPipelineAmounts(items, quotes)
	if view == "pipeline" {
		return h.renderSalesPipeline(c, f, items)
	}
	missingN := 0
	var missingKeep []model.SalesProject
	for i := range items {
		if model.SalesMissingInfo(&items[i]).ListNeeded() {
			missingN++
			missingKeep = append(missingKeep, items[i])
		}
	}
	if f.MissingNeeded {
		items = missingKeep
	}
	sortKey, dir := parseOptionalSort(c.QueryParam("sort"), c.QueryParam("dir"), "name,stage,customer,period,amount")
	if view == "list" && sortKey != "" {
		sortSalesProjects(items, sortKey, dir)
	}
	stages, _ := h.repo.StagesFor(f.DealType)
	rows := make([]map[string]interface{}, 0, len(items))
	listIDs := make([]string, 0, len(items))
	for i := range items {
		listIDs = append(listIDs, items[i].SalesID)
	}
	siteProg := h.repo.SalesSiteProgressMap(listIDs) // 95-236: 사이트가 있는 사업만 「n/m」을 붙인다
	for i := range items {
		def := model.FindSalesStage(stages, items[i].Stage)
		row := h.viewProject(c, &items[i], def)
		if pr, ok := siteProg[items[i].SalesID]; ok {
			row["SiteProgress"] = pr.Label()
			row["SiteComplete"] = pr.Complete()
		}
		rows = append(rows, row)
	}
	fromTask := strings.TrimSpace(c.QueryParam("from_task"))
	dealType, buildHref, supplyHref, newHref, resetHref, filterQ := salesDealBoardLinks("/sales", view, f, fromTask)
	if sortKey != "" {
		if filterQ != "" {
			filterQ += "&"
		}
		filterQ += "sort=" + url.QueryEscape(sortKey) + "&dir=" + url.QueryEscape(dir)
	}
	sortBase := salesListFilterValues(f, view, fromTask)
	hrefs := sortLinkHrefs("/sales", sortBase, []string{"name", "stage", "customer", "period", "amount"}, sortKey, dir)
	lastAct, _ := h.repo.LatestActivityDateBySales()
	kanbanCols := salesProjectKanban(items, stages, fromTask, lastAct, nil, "", false)
	planSums := h.repo.SalesStructureSummaries(listIDs, time.Now().Format("2006-01-02")) // 95-264: 단계가 있는 건만
	closedIDs := map[string]bool{}
	for i := range items {
		closedIDs[items[i].SalesID] = items[i].Stage == model.SalesStage4Closed
	}
	for ci := range kanbanCols {
		for ki := range kanbanCols[ci].Items {
			card := &kanbanCols[ci].Items[ki]
			if sm, ok := planSums[card.ID]; ok {
				card.PlanHas, card.PlanPct, card.PlanLate = true, sm.Pct, planLateShown(sm, closedIDs[card.ID])
			}
		}
	}
	for _, row := range rows {
		if id, _ := row["SalesID"].(string); id != "" {
			if sm, ok := planSums[id]; ok {
				row["PlanHas"], row["PlanPct"], row["PlanLate"] = true, sm.Pct, planLateShown(sm, closedIDs[id])
			}
		}
	}
	kanbanTotal := 0
	for _, col := range kanbanCols {
		kanbanTotal += col.Count
	}
	users := listAssignableForPicker(h.userRepo, c)
	hidden, _ := h.repo.CountHiddenClosed(f)
	hiddenDormant, _ := h.repo.CountHiddenDormant(f)
	targets, _ := h.codeRepo.ActiveByGroup("sales_contract_target")
	bizTypes, _ := h.codeRepo.ActiveByGroup(model.SalesCodeGroupBizType)
	budgetSt, _ := h.codeRepo.ActiveByGroup(model.SalesCodeGroupBudgetStatus)
	groups, _ := h.repo.ListGroups(false)
	groupBy := strings.TrimSpace(c.QueryParam("group_by"))
	var groupSections []map[string]interface{}
	if groupBy == "category" {
		groupSections = h.salesGroupSections(items, rows, quotes, groups)
	}
	return c.Render(http.StatusOK, "sales/list.html", map[string]interface{}{
		"Title": "영업 사업", "Active": NavSalesPipeline,
		"Projects": rows, "Stages": stages,
		"KanbanColumns": kanbanCols,
		"KanbanTotal":   kanbanTotal,
		"KanbanDrag":    canWriteSales(c),
		"KanbanDrop":    "sales",
		"KanbanHint":    "열 = 단계. 사업 종료는 상세에서만 합니다.",
		"Timeline":      model.BuildSalesTimelineAxis(items, stages, time.Now()),
		"View":          view,
		"FilterQ":       filterQ,
		"Filter":        f,
		"DealType":      dealType,
		"DealBuildHref": buildHref, "DealSupplyHref": supplyHref,
		"NewHref": newHref, "FilterReset": resetHref,
		"Search": f.Search, "Status": f.Status, "Stage": f.Stage,
		"Owner": f.Owner, "Period": f.Period, "Customer": f.Customer, "AmountConfirmed": f.AmountConfirmed,
		"IncludeClosed": f.IncludeClosed, "IncludeDormant": f.IncludeDormant, "CloseReason": f.CloseReason, "HiddenClosed": hidden,
		"HiddenDormant":  hiddenDormant,
		"ContractTarget": f.ContractTarget, "ContractTargets": targets,
		"BizType": f.BizType, "BizTypes": bizTypes, "BudgetYear": f.BudgetYear, "BudgetStatus": f.BudgetStatus, "BudgetStatuses": budgetSt,
		"GroupID": f.GroupID, "Groups": groups, "GroupBy": groupBy, "GroupSections": groupSections,
		"PeriodOptions":   salesPeriodOptions(time.Now()),
		"Users":           users,
		"FilterAction":    "/sales",
		"ShowOwnerFilter": SalesVisibilityScope(c).ShowOwnerFilter,
		"CanWrite":        canWriteSales(c),
		"FlashOK":         c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
		"FormError":           querySalesErr(c.QueryParam("err")),
		"FromTask":            fromTask,
		"ShowPipelineMetrics": false,
		"Sort":                sortKey,
		"Dir":                 dir,
		"SortHref":            hrefs,
		"SortSelect":          sortSelectOptions(salesListSortCols(), hrefs, sortKey, dir),
		"ShowMissingFilter":   true,
		"MissingNeeded":       f.MissingNeeded,
		"MissingCount":        missingN,
	})
}

func (h *SalesHandler) Dashboard(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	now := time.Now()
	today := now.Format("2006-01-02")
	ym := now.Format("2006-01")
	listF := repository.SalesListFilter{Status: model.SalesStatusActive}
	applySalesMyScopeToList(c, &listF)
	items, err := h.repo.ListFilter(listF)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].SalesID)
	}
	quotes, _ := h.repo.QuotesBySalesIDs(ids)
	model.ApplySalesPipelineAmounts(items, quotes)
	pipe, err := h.repo.PipelineFilter(now, nil, listF)
	if err != nil {
		return err
	}
	stages, _ := h.repo.Stages()
	actF := visibleActivityFilter(c)
	actF.Day = today
	acts, _ := h.repo.ListActivitiesFilter(actF)
	types, _ := h.repo.ActivityTypes()
	nextBy, _ := h.repo.LatestNextBySales()
	rows := model.BuildSalesDashRows(items, stages, nextBy, 8)
	maxAmt := int64(0)
	for _, st := range pipe.Stages {
		if st.Amount > maxAmt {
			maxAmt = st.Amount
		}
	}
	migrated, _ := h.repo.ListMigratedUncheckedFilter(listF)
	closedF := repository.SalesListFilter{IncludeClosed: true}
	applySalesMyScopeToList(c, &closedF)
	closed, _ := h.repo.ListFilter(closedF)
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
	dormantF := repository.SalesListFilter{IncludeDormant: true, Status: model.SalesStatusDormant}
	applySalesMyScopeToList(c, &dormantF)
	dormant, _ := h.repo.ListFilter(dormantF)
	dQuotes, _ := h.repo.QuotesBySalesIDs(func() []string {
		ids := make([]string, 0, len(dormant))
		for i := range dormant {
			ids = append(ids, dormant[i].SalesID)
		}
		return ids
	}())
	dN, dAmt := model.DormantSummary(dormant, model.GroupQuotesBySales(dQuotes))
	due, _ := h.repo.ListDormantDue(ym)
	pinned, _ := h.repo.ListPinnedGroups()
	pinRows := make([]map[string]interface{}, 0, len(pinned))
	pinIDs := []string{}
	pinBy := map[string][]model.SalesProject{}
	for i := range pinned {
		ps, _ := h.repo.ResolveGroupProjects(&pinned[i])
		pinBy[pinned[i].GroupID] = ps
		for _, p := range ps {
			pinIDs = append(pinIDs, p.SalesID)
		}
	}
	pinQ, _ := h.repo.QuotesBySalesIDs(pinIDs)
	pinQM := model.GroupQuotesBySales(pinQ)
	for i := range pinned {
		g := pinned[i]
		cnt, amt, w := model.SalesGroupTotalsAllowDup(pinBy[g.GroupID], pinQM)
		pinRows = append(pinRows, map[string]interface{}{
			"Group": g, "Count": cnt, "Amount": model.FormatSalesMoney(int64(amt)), "Weighted": model.FormatSalesMoney(int64(w)),
			"Href": "/sales?group_id=" + g.GroupID,
		})
	}
	var unpromoted []model.ContractRow
	if h.projectRepo != nil {
		uf := salesContractUnionFilter(c)
		if urows, err := h.projectRepo.ListContractUnion(uf); err == nil {
			annotateSalesContractManage(c, urows)
			for _, r := range urows {
				if r.PromotePossible {
					unpromoted = append(unpromoted, r)
				}
			}
		}
	}
	overdue, overdueTotal := h.repo.OverduePackages(currentUserID(c), today, 10) // 95-264: 내 담당 영업 건의 수행 지연
	return c.Render(http.StatusOK, "sales/dashboard.html", map[string]interface{}{
		"OverduePlan":      overdue,
		"OverduePlanTotal": overdueTotal,
		"Title":         "영업 대시보드",
		"Active":        NavSalesDashboard,
		"Unpromoted":    unpromoted,
		"UnpromotedN":   len(unpromoted),
		"Pipe":          pipe,
		"OpenCount":     model.CountOpenSales(items),
		"MonthWon":      model.FormatSalesMoney(model.SumMonthWon(items, ym)),
		"TodayActs":     acts,
		"ActivityTypes": types,
		"Opps":          rows,
		"StageMax":      maxAmt,
		"Migrated":      migrated,
		"MigratedN":     len(migrated),
		"Drop":          model.BuildSalesDropDash(closed, yearStart, today),
		"Judge":         model.BuildSalesJudgeAccuracy(closed),
		"DormantN":      dN, "DormantAmount": model.FormatSalesMoney(int64(dAmt)),
		"DormantDueN":   len(due),
		"PinnedGroups":  pinRows,
		"CanWriteSales": canWriteSales(c),
	})
}

func (h *SalesHandler) New(c echo.Context) error {
	if !canWriteSalesDeal(c) {
		return echo.ErrForbidden
	}
	if strings.TrimSpace(c.QueryParam("mode")) == "quick" || strings.TrimSpace(c.QueryParam("quick_quote")) == "1" {
		return c.Redirect(http.StatusSeeOther, "/sales/quick-quote")
	}
	p := &model.SalesProject{
		Status:       model.SalesStatusActive,
		BudgetStatus: model.SalesBudgetUnknown,
	}
	if prevID := strings.TrimSpace(c.QueryParam("prev")); prevID != "" {
		if prev, err := h.repo.Get(prevID); err == nil && prev != nil {
			p.CustomerID = prev.CustomerID
			p.ProspectName = prev.ProspectName
			p.Name = prev.Name
			p.SalesOwner = prev.SalesOwner
			p.SalesOwnerID = prev.SalesOwnerID
			p.SalesOwnerIDs = prev.SalesOwnerIDs
			p.ContractTarget = prev.ContractTarget
			p.ProcurementRoute = prev.ProcurementRoute
			p.ContractMethod = prev.ContractMethod
			p.BidEvalMethod = prev.BidEvalMethod
			p.MallContractType = prev.MallContractType
			p.PrevSalesID = prev.SalesID
			p.IsTentativeName = true
		}
	}
	if strings.TrimSpace(p.SalesOwnerID) == "" && len(p.SalesOwnerIDs) == 0 {
		if uid := strings.TrimSpace(ctxString(c, "user_id")); uid != "" {
			p.SalesOwnerID = uid
			p.SalesOwnerIDs = []string{uid}
			p.SalesOwner = ctxString(c, "user_name")
		}
	}
	p.Stage = model.DefaultSalesStageCodeFor(p.DealType)
	return h.renderForm(c, p, false, "")
}

func (h *SalesHandler) Create(c echo.Context) error {
	if !canWriteSalesDeal(c) {
		return echo.ErrForbidden
	}
	limitSalesUploadBody(c)
	p := h.parseForm(c)
	if err := model.ApplySalesTentative(p); err != nil {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
		}
		return h.renderForm(c, p, false, err.Error())
	}
	org, err := resolveInsertOrg(c)
	if err != nil {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
		}
		return h.renderForm(c, p, false, err.Error())
	}
	p.OrgID = org
	ownerSkip := h.applySalesOwnerOnCreate(c, p)
	if msg := h.salesOwnerOrgErr(p); msg != "" {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": msg})
		}
		return h.renderForm(c, p, false, msg)
	}
	if err := h.repo.Create(p); err != nil {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "error": err.Error()})
		}
		return h.renderForm(c, p, false, err.Error())
	}
	quick := strings.TrimSpace(c.FormValue("quick_quote")) == "1"
	siteWarn, siteAdded, siteSkipped := "", 0, 0
	if !quick { // 95-236·258: 대상 사이트(선택). 사업은 이미 만들어졌으므로 실패해도 사업은 남기고 안내한다.
		if ids := salesSiteIDsFromForm(c); len(ids) > 0 {
			var err error
			if siteAdded, siteSkipped, err = h.repo.AddSalesSites(p.SalesID, ids, ctxString(c, "user_name")); err != nil {
				siteWarn = err.Error()
			}
		}
	}
	if !quick {
		_ = h.repo.ReplaceSalesGroups(p.SalesID, c.Request().Form["group_id"], ctxString(c, "user_name"))
	}
	fails := h.saveInitialSalesFiles(c, p.SalesID)
	if wantsJSON(c) {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"ok": true, "sales_id": p.SalesID, "sales_no": p.DisplayNo(), "name": p.Name,
			"attach_fails": fails,
		})
	}
	if quick {
		return c.Redirect(http.StatusSeeOther, "/sales/quick-quote")
	}
	loc := "/sales/" + p.SalesID + "?ok=created"
	if from := strings.TrimSpace(c.FormValue("from_task")); from != "" {
		loc = "/sales/" + p.SalesID + "?tab=timeline&from_task=" + url.QueryEscape(from) + "&ok=created"
	}
	if len(fails) > 0 {
		loc += "&attach_warn=" + url.QueryEscape(strings.Join(fails, " "))
	}
	if ownerSkip {
		loc += "&owner_skip=1"
	}
	if siteWarn != "" {
		loc += "&site_warn=" + url.QueryEscape(siteWarn)
	}
	if siteAdded > 0 || siteSkipped > 0 {
		loc += "&site_added=" + strconv.Itoa(siteAdded) + "&site_skipped=" + strconv.Itoa(siteSkipped)
	}
	return c.Redirect(http.StatusSeeOther, loc)
}

func (h *SalesHandler) Show(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	p, err := h.repo.Get(c.Param("id"))
	if err != nil {
		log.Printf("sales Show %s: %v", c.Param("id"), err)
		return c.Redirect(http.StatusSeeOther, "/sales?err=sales_missing")
	}
	stages, _ := h.repo.StagesFor(p.DealType)
	def := model.FindSalesStage(stages, p.Stage)
	hist, _ := h.repo.ListHistory(p.SalesID)
	acts, _ := h.repo.ListActivities(p.SalesID)
	changes, _ := h.repo.ListChanges(p.SalesID)
	parties, _ := h.repo.ListParties(p.SalesID, true)
	types, _ := h.repo.ActivityTypes()
	methods, _ := h.repo.ActivityMethods()
	typeGroups := model.SalesActTypeGroups(p.Stage, types)
	users := listAssignableForPicker(h.userRepo, c)
	partyTypes, _ := h.repo.PartyTypes()
	partyRoles, _ := h.repo.PartyRoles()
	var contacts []model.Contact
	if p.CustomerID != "" && h.contactRepo != nil {
		contacts, _ = h.contactRepo.ListByCustomer(p.CustomerID)
	}
	timeline := model.MergeSalesTimeline(acts, hist, changes)
	if pk := strings.TrimSpace(c.QueryParam("pkg")); pk != "" { // 95-264: 하부 업무에 연결된 활동만 보기
		var only []model.SalesActivity
		for _, a := range acts {
			if a.PackageID == pk {
				only = append(only, a)
			}
		}
		timeline = model.MergeSalesTimeline(only, nil, nil)
	}
	memos, _ := h.repo.ListMemos(p.SalesID)
	var nextTask *model.WorkTask
	var nextActions []model.WorkAction
	nextBy, _ := h.repo.LatestNextBySales()
	if nx, ok := nextBy[p.SalesID]; ok && h.wbRepo != nil {
		if t, err := h.wbRepo.GetTaskBySource(model.WBSourceSalesActivity, nx.ActivityID, model.WBSourceRoleNext); err == nil && t != nil {
			nextTask = t
			nextActions, _ = h.wbRepo.ListActions(t.TaskID)
		}
	}
	tab := strings.TrimSpace(c.QueryParam("tab"))
	if tab != "parties" && tab != "plan" {
		tab = "timeline"
	}
	var activeParties, inactiveParties []model.SalesParty
	for _, pt := range parties {
		if pt.IsActive {
			activeParties = append(activeParties, pt)
		} else {
			inactiveParties = append(inactiveParties, pt)
		}
	}
	var workProjectID string
	if h.projectRepo != nil {
		if wp, err := h.projectRepo.GetBySalesID(p.SalesID); err == nil && wp != nil {
			workProjectID = wp.ProjectID
		}
	}
	fromTaskID := strings.TrimSpace(c.QueryParam("from_task"))
	var fromTask *model.WorkTask
	if fromTaskID != "" && h.wbRepo != nil {
		fromTask, _ = h.wbRepo.GetTask(fromTaskID)
	}
	quotes, _ := h.repo.QuotesBySalesIDs([]string{p.SalesID})
	var salesFiles []model.Attachment
	if h.attach != nil && h.attach.repo != nil {
		salesFiles, _ = h.attach.repo.ListByRef(model.RefTypeSalesProject, p.SalesID)
	}
	model.ApplySalesPipelineAmount(p, quotes)
	allGroups, _ := h.repo.ListGroups(false)
	selGroups, _ := h.repo.GroupsContaining(p)
	stageProg := model.BuildSalesStageProgress(p, acts, quotes, time.Now().Format("2006-01-02"))
	showStageProg := !p.IsSupply() && (p.Stage == model.SalesStage4Discover || p.Stage == model.SalesStage4Propose || p.Stage == model.SalesStage4Bid)
	planPhases, _ := h.repo.LoadSalesStructure(p.SalesID, time.Now().Format("2006-01-02")) // 95-264
	packageActs := map[string][]model.SalesActivity{}
	for _, a := range acts {
		if a.PackageID != "" && len(packageActs[a.PackageID]) < 5 {
			packageActs[a.PackageID] = append(packageActs[a.PackageID], a)
		}
	}
	activityPackages := h.repo.ActivePackageChoices(p.SalesID)
	planNames := map[string]string{}
	for _, u := range users {
		planNames[u.UserID] = u.FullName
	}
	for i := range planPhases {
		for j := range planPhases[i].Packages {
			planPhases[i].Packages[j].AssigneeName = planNames[planPhases[i].Packages[j].AssigneeUID]
		}
	}
	planSummary := model.SummarizeSalesStructure(planPhases)
	sites, _ := h.repo.ListSalesSites(p.SalesID) // 95-236
	var activitySites []model.SalesSite
	for _, st := range sites {
		if !st.Excluded {
			activitySites = append(activitySites, st)
		}
	}
	siteProg := model.SalesSitesProgress(sites)
	sitePg := pageSalesSites(sites, strings.TrimSpace(c.QueryParam("site_q")), strings.TrimSpace(c.QueryParam("site_status")), c.QueryParam("site_page"), "/sales/"+p.SalesID)
	siteAdded, _ := strconv.Atoi(c.QueryParam("site_added"))
	siteSkipped, _ := strconv.Atoi(c.QueryParam("site_skipped"))
	data := map[string]interface{}{
		"Title": p.DisplayNo() + " · " + p.Name, "Active": NavSalesPipeline,
		"Sites":               sites,
		"SitePage":            sitePg.Rows,
		"SitePageNo":          sitePg.Page,
		"SitePages":           sitePg.Pages,
		"SitePageSize":        sitePg.PageSize,
		"SiteTotalAll":        len(sites),
		"SiteTotalShown":      sitePg.Total,
		"SiteQ":               sitePg.Q,
		"SiteStatus":          sitePg.Status,
		"SitePrevHref":        sitePg.PrevHref,
		"SiteNextHref":        sitePg.NextHref,
		"SiteAdded":           siteAdded,
		"SiteSkipped":         siteSkipped,
		"ActivitySites":       activitySites,
		"ActivitySitesMany":   len(activitySites) > salesActivitySiteSelectMax,
		"SiteProgress":        siteProg,
		"SiteWarn":            strings.TrimSpace(c.QueryParam("site_warn")),
		"Project":             h.viewProject(c, p, def),
		"Raw":                 p,
		"WorkProjectID":       workProjectID,
		"CanPromoteSales":     model.CanPromoteSales(p),
		"CanPromote":          model.CanPromoteSales(p) && workProjectID == "" && canManageSalesProject(c, p),
		"ShowProgress":        showStageProg,
		"Progress":            model.SalesProposalProgressFrom(acts),
		"StageProgress":       stageProg,
		"Stages":              stages,
		"History":             hist,
		"Activities":          acts,
		"Changes":             changes,
		"Timeline":            timeline,
		"ActivityTypes":       types,
		"ActivityMethods":     methods,
		"TypeGroups":          typeGroups,
		"ProjectStage":        p.Stage,
		"ProjectStageLabel":   model.SalesActStageLabel(p.Stage),
		"Users":               users,
		"Phases":              planPhases,
		"PackageActs":         packageActs,
		"PlanSiteOptions":     planSiteOptions(sites),
		"ActivityPackages":    activityPackages,
		"PkgFilter":           strings.TrimSpace(c.QueryParam("pkg")),
		"PlanSummary":         planSummary,
		"PlanCanWrite":        canWriteSales(c) && p.Stage != model.SalesStage4Closed,
		"PlanClosedNote":      p.Stage == model.SalesStage4Closed && len(planPhases) > 0,
		"PlanUsers":           users,
		"PlanWarn":            strings.TrimSpace(c.QueryParam("plan_warn")),
		"PlanOK":              strings.TrimSpace(c.QueryParam("plan_ok")),
		"PartyTypes":          partyTypes,
		"PartyRoles":          partyRoles,
		"Parties":             parties,
		"ActiveParties":       activeParties,
		"InactiveParties":     inactiveParties,
		"Contacts":            contacts,
		"Tab":                 tab,
		"ActView":             salesActView(c.QueryParam("actview")),
		"ActGroup":            salesActGroup(c.QueryParam("group")),
		"ActCols":             salesActivityKanban(acts, c.QueryParam("group"), types, stages),
		"KanbanColumns":       salesActivityKanbanColumns(acts, c.QueryParam("group"), types, stages),
		"KanbanDrag":          canWriteSales(c),
		"KanbanDrop":          "act",
		"KanbanHint":          "열 = 활동 유형. 카드를 끌어 옮깁니다.",
		"FormAction":          "/sales/" + p.SalesID + "/activities",
		"FixedSalesID":        p.SalesID,
		"DefaultOwner":        ctxString(c, "user_name"),
		"PartyHints":          model.CustomerPartyHintNames(parties),
		"Today":               time.Now().Format("2006-01-02"),
		"CanWrite":            canWriteSales(c),
		"CanManage":           canManageSalesProject(c, p),
		"NextAction":          model.SalesNextActionOf(p, workProjectID, salesNextActionEnabled(c, p)),
		"CanDrop":             canDropSales(c, p) && p.Status == model.SalesStatusActive && !p.IsDormant(),
		"CanDeleteSales":      canDeleteThisSales(c, p) && workProjectID == "",
		"DeleteWarn":          salesDeleteWarn(p.SalesID, h.repo),
		"CanSleep":            canManageSalesProject(c, p) && p.Status == model.SalesStatusActive && p.Stage != model.SalesStage4Closed,
		"CanWake":             canManageSalesProject(c, p) && p.IsDormant(),
		"DormantUntilDefault": model.DefaultDormantUntil(time.Now(), h.repo.DormantDefaultMonth()),
		"SalesGroups":         selGroups,
		"AllGroups":           allGroups,
		"CanEditOthers":       isAdminRole(c) || isOfficeRole(c),
		"CurrentUser":         ctxString(c, "user_name"),
		"FlashOK":             c.QueryParam("ok"), "FlashErr": c.QueryParam("err"),
		"Warn":           c.QueryParam("warn"),
		"FormError":      querySalesErr(c.QueryParam("err")),
		"AttachWarn":     strings.TrimSpace(c.QueryParam("attach_warn")),
		"FromTask":       fromTask,
		"SalesFiles":     salesFiles,
		"Memos":          memos,
		"NextTask":       nextTask,
		"NextActions":    nextActions,
		"WinProbChoices": []int{10, 20, 30, 40, 50, 60, 70, 80, 90},
		"ListBack":       salesListBack(c, p),
		"MissingInfo":    model.SalesMissingInfo(p),
		"OwnerSkip":      c.QueryParam("owner_skip") == "1",
	}
	if strings.TrimSpace(c.QueryParam("modal")) == "1" {
		return RenderPartial(c, "sales/modal.html", data)
	}
	return c.Render(http.StatusOK, "sales/show.html", data)
}

func (h *SalesHandler) Edit(c echo.Context) error {
	p, err := h.loadManagedSales(c)
	if err != nil {
		return err
	}
	return h.renderForm(c, p, true, "")
}

func (h *SalesHandler) Update(c echo.Context) error {
	cur, err := h.loadManagedSales(c)
	if err != nil {
		return err
	}
	limitSalesUploadBody(c)
	p := h.parseForm(c)
	p.SalesID = cur.SalesID
	p.Stage = cur.Stage
	p.Status = cur.Status
	p.LegacyStage = cur.LegacyStage
	p.WonAt = cur.WonAt
	if p.BudgetYear == 0 {
		p.BudgetYear = cur.BudgetYear
	}
	if p.ContractedAt == "" {
		p.ContractedAt = cur.ContractedAt
	}
	if p.LostReason == "" {
		p.LostReason = cur.LostReason
	}
	p.OrgID = cur.OrgID
	if err := model.ApplySalesTentative(p); err != nil {
		p.SalesID = cur.SalesID
		return h.renderForm(c, p, true, err.Error())
	}
	if msg := h.salesOwnerOrgErr(p); msg != "" {
		p.SalesID = cur.SalesID
		return h.renderForm(c, p, true, msg)
	}
	if err := h.repo.Update(p, ctxString(c, "user_name")); err != nil {
		p.SalesID = cur.SalesID
		return h.renderForm(c, p, true, err.Error())
	}
	_ = h.repo.ReplaceSalesGroups(p.SalesID, c.Request().Form["group_id"], ctxString(c, "user_name"))
	fails := h.saveInitialSalesFiles(c, p.SalesID)
	loc := "/sales/" + p.SalesID + "?ok=updated"
	if len(fails) > 0 {
		loc += "&attach_warn=" + url.QueryEscape(strings.Join(fails, " "))
	}
	return c.Redirect(http.StatusSeeOther, loc)
}

func (h *SalesHandler) Delete(c echo.Context) error {
	id := c.Param("id")
	p, err := h.repo.Get(id)
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales?err=notfound")
	}
	if !canDeleteThisSales(c, p) {
		return echo.ErrForbidden
	}
	reason := strings.TrimSpace(c.FormValue("reason"))
	if reason == "" {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=delete_reason")
	}
	if h.projectRepo != nil {
		if wp, err := h.projectRepo.GetBySalesID(id); err == nil && wp != nil {
			return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=delete_promoted")
		}
	}
	if err := h.repo.Delete(id, reason); err != nil {
		if err == sql.ErrNoRows {
			return c.Redirect(http.StatusSeeOther, "/sales?err=notfound")
		}
		if err.Error() == "promoted" {
			return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=delete_promoted")
		}
		if err.Error() == "reason" {
			return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=delete_reason")
		}
		return err
	}
	return c.Redirect(http.StatusSeeOther, "/sales?ok=deleted")
}

func salesDeleteWarn(id string, repo *repository.SalesRepo) string {
	if repo == nil {
		return ""
	}
	nQ, nA, nO, _ := repo.CountDependents(id)
	return fmt.Sprintf("견적 %d건 · 활동 %d건 · 수주 %d건이 함께 지워집니다", nQ, nA, nO)
}

func (h *SalesHandler) Activities(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	pageView := salesActivitiesPageView(c)
	if pageView == "log" || pageView == "project" {
		data, err := h.renderActivitiesLogData(c)
		if err != nil {
			return err
		}
		if pageView == "project" {
			projF := repository.SalesListFilter{IncludeClosed: true, IncludeDormant: true}
			applySalesVisibilityToList(c, &projF)
			projects, _ := h.repo.ListFilter(projF)
			acts, _ := data["Activities"].([]model.SalesActivity)
			if acts == nil {
				if groups, ok := data["DayGroups"].([]model.SalesActivityDayGroup); ok {
					for _, g := range groups {
						acts = append(acts, g.Items...)
					}
				}
			}
			data["View"] = "project"
			data["ProjectGroups"] = model.GroupSalesActivitiesByProject(acts, projects)
		}
		if strings.TrimSpace(c.QueryParam("partial")) == "1" {
			return h.renderSalesActMain(c, data)
		}
		return c.Render(http.StatusOK, "sales/activities.html", data)
	}
	date := strings.TrimSpace(c.QueryParam("date"))
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	if err := model.RequireAppDateYear(date); err != nil {
		date = time.Now().Format("2006-01-02")
	}
	assigneeFilter := strings.TrimSpace(c.QueryParam("assignee"))
	vis := SalesVisibilityScope(c)
	view := pageView
	group := salesActGroup(c.QueryParam("group"))
	base, err := time.Parse("2006-01-02", date)
	if err != nil {
		base = time.Now()
		date = base.Format("2006-01-02")
	}

	placed, err := h.wbRepo.ListTasksByDate(date)
	if err != nil {
		return err
	}
	var salesTasks []model.WorkTask
	for _, t := range placed {
		if t.SourceType == model.WBSourceSalesActivity {
			salesTasks = append(salesTasks, t)
		}
	}
	memberMap := map[string][]model.WorkTaskMember{}
	if ids := taskIDsOf(salesTasks); len(ids) > 0 {
		if m, err := h.wbRepo.ListMembersByTaskIDs(ids); err == nil {
			memberMap = m
		}
	}

	users := listAssignableForPicker(h.userRepo, c)
	var salesNames []string
	var order []string
	seenName := map[string]bool{}
	for _, u := range users {
		n := strings.TrimSpace(u.FullName)
		if n == "" || seenName[n] {
			continue
		}
		seenName[n] = true
		order = append(order, n)
		if u.Role == model.RoleSales {
			salesNames = append(salesNames, n)
		}
	}
	sort.Strings(order)
	sort.Strings(salesNames)

	toCard := func(t model.WorkTask) model.WBCard {
		card := taskCardFromWork(t)
		if t.SourceType == model.WBSourceSalesActivity {
			if sid := h.wbRepo.SalesIDByActivity(t.SourceID); sid != "" {
				card.SourceHref = "/sales/" + sid
				card.ActionHref = "/sales/" + sid
			}
		}
		return card
	}
	dateCol := RegisterColumn{Date: date, From: date, To: date, Label: date}
	dayCols := buildRegisterAssigneeColumnsAlways(dateCol, salesTasks, toCard, order, assigneeFilter, memberMap, salesNames)

	slotTimes := registerSlotTimes()
	gridH, slotTops := registerGridStyles(len(slotTimes))
	prev := base.AddDate(0, 0, -1).Format("2006-01-02")
	next := base.AddDate(0, 0, 1).Format("2006-01-02")
	filterQ := ""
	if assigneeFilter != "" {
		filterQ = "&assignee=" + url.QueryEscape(assigneeFilter)
	}

	var colorNames []string
	colorNames = append(colorNames, salesNames...)
	for _, t := range salesTasks {
		colorNames = append(colorNames, t.Assignee)
	}
	model.SetAssigneeColorOrder(colorNames)

	actTypes, _ := h.repo.ActivityTypes()
	actMethods, _ := h.repo.ActivityMethods()
	typeGroups := model.SalesActTypeGroups("", actTypes)
	stages, _ := h.repo.Stages()
	actCols := []salesActCol{}
	var kanbanCols []model.KanbanColumn
	if view == "kanban" {
		var acts []model.SalesActivity
		af := visibleActivityFilter(c)
		if c.QueryParam("scope") == "day" {
			af.Day = date
		}
		acts, _ = h.repo.ListActivitiesFilter(af)
		actCols = salesActivityKanban(acts, group, actTypes, stages)
		kanbanCols = salesActivityKanbanColumns(acts, group, actTypes, stages)
	}
	optF := repository.SalesListFilter{Status: model.SalesStatusActive}
	applySalesVisibilityToList(c, &optF)
	projects, _ := h.repo.ListFilter(optF)

	return c.Render(http.StatusOK, "sales/activities.html", map[string]interface{}{
		"Title":           "영업 활동",
		"Active":          NavSalesActivities,
		"Date":            date,
		"PrevDate":        prev,
		"NextDate":        next,
		"DayColumns":      dayCols,
		"SlotTimes":       slotTimes,
		"SlotRem":         registerSlotRem,
		"GridHeightStyle": gridH,
		"SlotTopStyles":   slotTops,
		"AssigneeColMin":  registerAssigneeColMinPx,
		"Assignees":       users,
		"AssigneeFilter":  assigneeFilter,
		"ShowOwnerFilter": vis.ShowOwnerFilter,
		"FilterQ":         filterQ,
		"CanWrite":        canWriteSales(c),
		"CanEditOthers":   isAdminRole(c) || isOfficeRole(c),
		"CurrentUser":     ctxString(c, "user_name"),
		"ShowHeaderAdd":   canWriteSales(c) && view != "day",
		"LogQuery":        "",
		"TypeQuery":       "",
		"View":            view,
		"ActGroup":        group,
		"ActCols":         actCols,
		"KanbanColumns":   kanbanCols,
		"KanbanDrag":      canWriteSales(c),
		"KanbanDrop":      "act",
		"KanbanHint":      "열 = 활동 유형. 카드를 끌어 옮깁니다.",
		"ActivityTypes":   actTypes,
		"ActivityMethods": actMethods,
		"TypeGroups":      typeGroups,
		"Today":           time.Now().Format("2006-01-02"),
		"FormAction":      "/sales/activities",
		"SalesOptions":    projects,
		"DefaultOwner":    ctxString(c, "user_name"),
		"Users":           users,
		"PartyHints":      []string{},
		"Scope":           c.QueryParam("scope"),
	})
}

func (h *SalesHandler) Pipeline(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	q := c.QueryParams()
	if q.Get("view") == "" && q.Get("display") == "" {
		q.Set("view", "pipeline")
	}
	loc := "/sales"
	if enc := q.Encode(); enc != "" {
		loc += "?" + enc
	}
	return c.Redirect(http.StatusMovedPermanently, loc)
}

func (h *SalesHandler) renderForm(c echo.Context, p *model.SalesProject, isEdit bool, formErr string) error {
	stages, _ := h.repo.StagesFor(p.DealType)
	customers, _ := h.customerRepo.ListParties()
	users := listAssignableForPicker(h.userRepo, c)
	sources, _ := h.codeRepo.ListByGroup(model.SalesCodeGroupLeadSource)
	targets, _ := h.codeRepo.ActiveByGroup("sales_contract_target")
	routes, _ := h.codeRepo.ActiveByGroup("sales_procurement_route")
	methods, _ := h.codeRepo.ActiveByGroup("sales_contract_method")
	evals, _ := h.codeRepo.ActiveByGroup("sales_bid_eval_method")
	malls, _ := h.codeRepo.ActiveByGroup("sales_mall_contract_type")
	bizTypes, _ := h.codeRepo.ActiveByGroup(model.SalesCodeGroupBizType)
	budgetSt, _ := h.codeRepo.ActiveByGroup(model.SalesCodeGroupBudgetStatus)
	groups, _ := h.repo.ListGroups(false)
	sel := map[string]bool{}
	if p.SalesID != "" {
		got, _ := h.repo.GroupsContaining(p)
		for _, g := range got {
			sel[g.GroupID] = true
		}
	}
	title := "영업 사업 등록"
	if isEdit {
		title = "영업 사업 수정"
	}
	def := model.FindSalesStage(stages, p.Stage)
	fromTask := strings.TrimSpace(c.QueryParam("from_task"))
	if fromTask == "" {
		fromTask = strings.TrimSpace(c.FormValue("from_task"))
	}
	listBack := "/sales"
	parts := model.SalesPeriodInputParts(p.ExpectedYM, p.ExpectedPrecision)
	if strings.TrimSpace(p.Stage) == "" {
		p.Stage = model.DefaultSalesStageCodeFor(p.DealType)
	}
	prob := model.SalesProbability(p)
	hint := model.SalesFormStageHintOf(p.Stage)
	sub := ""
	if p.Stage == model.SalesStage4Bid {
		sub = model.SalesBidStatusLabel(p.BidStatus)
	}
	if p.Stage == model.SalesStage4Closed {
		sub = model.SalesCloseReasonLabel(p.CloseReason)
	}
	custLabel := p.CustomerValue()
	if custLabel == "" {
		for _, cu := range customers {
			if cu.CustomerID == p.CustomerID {
				custLabel = cu.OrgName
				break
			}
		}
	}
	ownerLabel := p.SalesOwner
	if ownerLabel == "" {
		for _, u := range users {
			if u.UserID == p.SalesOwnerID {
				ownerLabel = u.FullName
				break
			}
		}
	}
	leadLabel := ""
	for _, s := range sources {
		if s.CodeValue == p.LeadSource {
			leadLabel = s.CodeName
			break
		}
	}
	amtLabel := p.AmountLabel()
	orgHome := loginHomeOrg(c)
	orgSelected := strings.TrimSpace(p.OrgID)
	if orgSelected == "" {
		orgSelected = orgHome
	}
	var atts []model.Attachment
	if isEdit && h.attach != nil && h.attach.repo != nil && p.SalesID != "" {
		atts, _ = h.attach.repo.ListByRef(model.RefTypeSalesProject, p.SalesID)
	}
	return c.Render(http.StatusOK, "sales/form.html", map[string]interface{}{
		"Title": title, "Active": NavSales,
		"Project": p, "IsEdit": isEdit, "FormError": formErr,
		"Stages": stages, "Customers": customers, "Users": users, "LeadSources": sources,
		"ContractTargets": targets, "ProcurementRoutes": routes, "ContractMethods": methods,
		"BidEvalMethods": evals, "MallContractTypes": malls,
		"BizTypes": bizTypes, "BudgetStatuses": budgetSt, "Groups": groups, "SelectedGroups": sel,
		"DisplayStage":  p.DisplayStage(def),
		"FromTask":      fromTask,
		"ListBack":      listBack,
		"PeriodYear":    parts.Year,
		"PeriodQuarter": parts.Quarter,
		"PeriodHalf":    parts.Half,
		"StageProb":     prob,
		"StageHint":     hint,
		"StageSub":      sub,
		"Open02":        model.SalesFormOpen02(formErr),
		"Open03":        model.SalesFormOpen03(formErr),
		"Sum02":         model.SalesFormCollapsedSum(custLabel, amtLabel, leadLabel),
		"Sum03":         model.SalesFormCollapsedSum(ownerLabel, p.PeriodLabel()),
		"Attachments":   atts,
		"CanManage":     !isEdit || canManageSalesProject(c, p),
		"OrgChoices":    insertOrgChoices(c),
		"OrgSelected":   orgSelected,
		"OrgRequired":   canSwitchOrg(c),
		"OrgLocked":     !canSwitchOrg(c),
		"OrgHomeName":   orgHome,
		"SalesOwnerOrgGroups": pickerOrgGroups(users, orgNameMap(h.orgs)),
		"SalesOwnerIDs":       p.SalesOwnerIDs,
		"SalesOwnerNames":     pickerNamesMap(users),
		"SalesOwnerGroups":    users,
	})
}

func (h *SalesHandler) parseForm(c echo.Context) *model.SalesProject {
	_ = c.Request().ParseMultipartForm(model.SalesInitialAttachMaxRequest)
	_ = c.Request().ParseForm()
	p := &model.SalesProject{
		Name:                    strings.TrimSpace(c.FormValue("name")),
		OrgID:                   currentOrg(c),
		IsTentativeName:         c.FormValue("is_tentative_name") == "1",
		TentativeName:           strings.TrimSpace(c.FormValue("tentative_name")),
		DealType:                "",
		Stage:                   strings.TrimSpace(c.FormValue("stage")),
		CustomerID:              strings.TrimSpace(c.FormValue("customer_id")),
		ProspectName:            strings.TrimSpace(c.FormValue("prospect_name")),
		ProspectRegion:          strings.TrimSpace(c.FormValue("prospect_region")),
		CustomerConfirmed:       c.FormValue("customer_confirmed") == "1",
		ExpectedPrecision:       strings.TrimSpace(c.FormValue("expected_precision")),
		ExpectedYMConfirmed:     c.FormValue("expected_ym_confirmed") == "1",
		ExpectedAmount:          parseSalesAmount(c.FormValue("expected_amount")),
		ExpectedAmountConfirmed: c.FormValue("expected_amount_confirmed") == "1",
		AmountVATIncluded:       c.FormValue("amount_vat_included") == "1",
		BidYM:                   strings.TrimSpace(c.FormValue("bid_ym")),
		RevenueYM:               strings.TrimSpace(c.FormValue("revenue_ym")),
		RevenueFrom:             strings.TrimSpace(c.FormValue("revenue_from")),
		RevenueTo:               strings.TrimSpace(c.FormValue("revenue_to")),
		BillingCycle:            strings.TrimSpace(c.FormValue("billing_cycle")),
		SalesOwnerID:            strings.TrimSpace(c.FormValue("sales_owner_id")),
		SalesOwnerIDs:           formStringList(c, "sales_owner_id"),
		SalesOwner:              strings.TrimSpace(c.FormValue("sales_owner")),
		Competitor:              strings.TrimSpace(c.FormValue("competitor")),
		LeadSource:              strings.TrimSpace(c.FormValue("lead_source")),
		LostReason:              strings.TrimSpace(c.FormValue("lost_reason")),
		Notes:                   strings.TrimSpace(c.FormValue("notes")),
		ContractedAt:            strings.TrimSpace(c.FormValue("contracted_at")),
		ContractTarget:          strings.TrimSpace(c.FormValue("contract_target")),
		ProcurementRoute:        strings.TrimSpace(c.FormValue("procurement_route")),
		ContractMethod:          strings.TrimSpace(c.FormValue("contract_method")),
		BidEvalMethod:           strings.TrimSpace(c.FormValue("bid_eval_method")),
		MallContractType:        strings.TrimSpace(c.FormValue("mall_contract_type")),
		PrevSalesID:             strings.TrimSpace(c.FormValue("prev_sales_id")),
		BizType:                 strings.TrimSpace(c.FormValue("biz_type")),
		BudgetStatus:            strings.TrimSpace(c.FormValue("budget_status")),
		Status:                  model.SalesStatusActive,
	}
	if p.IsTentativeName && p.TentativeName == "" {
		p.TentativeName = p.Name
	}
	p.ExpectedYM = model.SalesYMFromParts(p.ExpectedPrecision,
		c.FormValue("expected_year"), c.FormValue("expected_quarter"),
		c.FormValue("expected_half"), c.FormValue("expected_ym"))
	if p.BudgetStatus == "" {
		p.BudgetStatus = model.SalesBudgetUnknown
	}
	if y, err := strconv.Atoi(strings.TrimSpace(c.FormValue("budget_year"))); err == nil {
		p.BudgetYear = y
	}
	if strings.TrimSpace(c.FormValue("quick_quote")) == "1" {
		model.ApplyQuickQuoteClear(p)
	}
	model.ApplySalesCustomerExclusive(p)
	_ = model.ApplySalesTentative(p)
	if p.SalesOwnerID == "" && len(p.SalesOwnerIDs) > 0 {
		p.SalesOwnerID = p.SalesOwnerIDs[0]
	}
	if p.SalesOwnerID != "" && p.SalesOwner == "" && h.userRepo != nil {
		if u, err := h.userRepo.GetByID(p.SalesOwnerID); err == nil && u != nil {
			p.SalesOwner = u.FullName
		}
	}
	stages, _ := h.repo.StagesFor(p.DealType)
	if p.Stage == "" {
		p.Stage = model.DefaultSalesStageCodeFor(p.DealType)
	}
	def := model.FindSalesStage(stages, p.Stage)
	stageProb := 0
	if def != nil {
		stageProb = def.Probability
	}
	if p.IsSupply() {
		p.Probability = 0
		p.HasOverride = false
		p.OverrideValue = 0
		return p
	}
	rawProb := strings.TrimSpace(c.FormValue("probability"))
	if rawProb != "" {
		if n, err := strconv.Atoi(rawProb); err == nil {
			if n != stageProb {
				p.HasOverride = true
				p.OverrideValue = n
			}
		}
	}
	p.Probability = stageProb
	return p
}

func formStringList(c echo.Context, name string) []string {
	raw := c.Request().Form[name]
	if len(raw) == 0 {
		raw = c.Request().PostForm[name]
	}
	seen := map[string]struct{}{}
	var out []string
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func salesOwnerIDsOf(p *model.SalesProject) []string {
	if p == nil {
		return nil
	}
	ids := append([]string{}, p.SalesOwnerIDs...)
	if strings.TrimSpace(p.SalesOwnerID) != "" {
		ids = append(ids, p.SalesOwnerID)
	}
	return model.UniqueIDs(ids)
}

func (h *SalesHandler) userOrgMismatch(orgID, userID string) bool {
	if h == nil || h.userRepo == nil {
		return false
	}
	orgID = strings.TrimSpace(orgID)
	userID = strings.TrimSpace(userID)
	if orgID == "" || userID == "" {
		return false
	}
	u, err := h.userRepo.GetByID(userID)
	if err != nil || u == nil {
		return false
	}
	uo := strings.TrimSpace(u.OrgID)
	return uo != "" && uo != orgID
}

func (h *SalesHandler) applySalesOwnerOnCreate(c echo.Context, p *model.SalesProject) bool {
	if p == nil {
		return false
	}
	uid := strings.TrimSpace(ctxString(c, "user_id"))
	uname := strings.TrimSpace(ctxString(c, "user_name"))
	ids := salesOwnerIDsOf(p)
	p.SalesOwnerIDs = ids
	if strings.TrimSpace(p.SalesOwnerID) == "" && len(ids) > 0 {
		p.SalesOwnerID = ids[0]
	}
	fillSelf := func() {
		if uid == "" {
			return
		}
		p.SalesOwnerID = uid
		p.SalesOwnerIDs = []string{uid}
		if uname != "" {
			p.SalesOwner = uname
		} else if h.userRepo != nil {
			if u, err := h.userRepo.GetByID(uid); err == nil && u != nil {
				p.SalesOwner = u.FullName
			}
		}
	}
	if len(ids) == 0 {
		if uid == "" {
			return false
		}
		if h.userOrgMismatch(p.OrgID, uid) {
			return true
		}
		fillSelf()
		return false
	}
	onlySelf := uid != ""
	for _, id := range ids {
		if id != uid {
			onlySelf = false
			break
		}
	}
	if onlySelf && h.userOrgMismatch(p.OrgID, uid) {
		p.SalesOwnerID = ""
		p.SalesOwnerIDs = nil
		p.SalesOwner = ""
		return true
	}
	return false
}

func (h *SalesHandler) salesOwnerOrgErr(p *model.SalesProject) string {
	if h == nil || h.userRepo == nil || p == nil {
		return ""
	}
	org := strings.TrimSpace(p.OrgID)
	if org == "" {
		return ""
	}
	ids := p.SalesOwnerIDs
	if len(ids) == 0 && strings.TrimSpace(p.SalesOwnerID) != "" {
		ids = []string{p.SalesOwnerID}
	}
	for _, id := range ids {
		u, err := h.userRepo.GetByID(id)
		if err != nil || u == nil {
			continue
		}
		uo := strings.TrimSpace(u.OrgID)
		if uo != "" && uo != org {
			return "소속 부서가 다른 담당자는 넣을 수 없습니다"
		}
	}
	return ""
}

func sortSalesProjects(items []model.SalesProject, sortKey, dir string) {
	if len(items) == 0 || sortKey == "" {
		return
	}
	desc := dir == "desc"
	val := func(p model.SalesProject) string {
		switch sortKey {
		case "name":
			return strings.ToLower(p.Name)
		case "stage":
			return p.Stage
		case "customer":
			return strings.ToLower(p.CustomerValue())
		case "amount":
			return fmt.Sprintf("%020d", p.PipeAmount)
		default:
			return p.ExpectedYM
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := val(items[i]), val(items[j])
		if a != b {
			if desc {
				return a > b
			}
			return a < b
		}
		return false
	})
}

func (h *SalesHandler) viewProject(c echo.Context, p *model.SalesProject, def *model.SalesStageDef) map[string]interface{} {
	n, total := p.ConfirmedCount()
	customer := p.CustomerValue()
	period := p.PeriodLabel()
	if p.PipeSource == "" {
		model.ApplySalesPipelineAmount(p, nil)
	}
	amount := p.PipelineAmountLabel()
	amountUnc := p.AmountUnconfirmed()
	srcLabel := model.SalesAmountSourceLabel(p.PipeSource, p.PipeQuoteN)
	return map[string]interface{}{
		"SalesID":                 p.SalesID,
		"SalesNo":                 p.SalesNo,
		"DisplayNo":               p.DisplayNo(),
		"Name":                    p.Name,
		"IsTentativeName":         p.IsTentativeName,
		"NameConfirmed":           p.NameConfirmed(),
		"DealType":                model.NormalizeSalesDealType(p.DealType),
		"IsSupply":                p.IsSupply(),
		"Stage":                   p.Stage,
		"StageLabel":              stageLabel(def, p.Stage),
		"DisplayStage":            p.DisplayStage(def),
		"HasOverride":             false,
		"EffectiveProb":           p.EffectiveProbability(),
		"BidStatus":               p.BidStatus,
		"CloseReason":             p.CloseReason,
		"RFPReceivedAt":           p.RFPReceivedAt,
		"WinProb":                 p.WinProb,
		"ProbabilityFinal":        p.ProbabilityFinal,
		"AwardedAmount":           p.AwardedAmount,
		"ContractAmount":          p.ContractAmount,
		"ContractTarget":          p.ContractTarget,
		"ProcurementRoute":        p.ProcurementRoute,
		"ContractMethod":          p.ContractMethod,
		"BidEvalMethod":           p.BidEvalMethod,
		"MallContractType":        p.MallContractType,
		"DropReason":              p.DropReason,
		"PrevSalesID":             p.PrevSalesID,
		"Customer":                customer,
		"CustomerConfirmed":       p.CustomerConfirmed,
		"Period":                  period,
		"ExpectedYMConfirmed":     p.ExpectedYMConfirmed,
		"Amount":                  amount,
		"AmountSource":            srcLabel,
		"ExpectedAmountConfirmed": p.ExpectedAmountConfirmed,
		"AmountUnconfirmed":       amountUnc,
		"VATIncluded":             p.AmountVATIncluded,
		"Owner":                   p.SalesOwner,
		"OrgID":                   p.OrgID,
		"OrgLabel":                p.OrgLabel,
		"CanManage":               canManageSalesProject(c, p),
		"ForeignOrg":              strings.TrimSpace(p.OrgID) != "" && currentUserHomeOrg(c) != "" && strings.TrimSpace(p.OrgID) != currentUserHomeOrg(c),
		"ManageHint":              "타 조직 사업 · Owner만 변경",
		"Status":                  p.Status,
		"LostReason":              p.LostReason,
		"Notes":                   p.Notes,
		"WonAt":                   p.WonAt,
		"ContractedAt":            p.ContractedAt,
		"PONo":                    p.PONo,
		"DeliveredAt":             p.DeliveredAt,
		"Competitor":              p.Competitor,
		"LeadSource":              p.LeadSource,
		"ExpectedYM":              p.ExpectedYM,
		"ExpectedAmount":          p.ExpectedAmount,
		"ConfirmedCount":          n,
		"ConfirmedTotal":          total,
		"ConfirmationLabel":       p.ConfirmationLabel(),
		"Unconfirmed":             p.UnconfirmedItems(),
		"BizType":                 p.BizType,
		"BizTypeLabel":            model.SalesBizTypeLabel(p.BizType),
		"BudgetYear":              p.BudgetYear,
		"BudgetStatus":            p.BudgetStatus,
		"BudgetStatusLabel":       model.SalesBudgetStatusLabel(p.BudgetStatus),
		"DormantUntil":            p.DormantUntil,
		"DormantReason":           p.DormantReason,
		"IsDormant":               p.IsDormant(),
	}
}

func (h *SalesHandler) CreateActivity(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		id = strings.TrimSpace(c.FormValue("sales_id"))
	}
	a := h.parseActivityForm(c)
	a.SalesID = id
	replyErr := func(err error, link *model.WorkTask) error {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "code": salesErrCode(err), "error": err.Error()})
		}
		if id == "" {
			return c.Redirect(http.StatusSeeOther, "/sales/activities?err="+salesErrCode(err))
		}
		q := "/sales/" + id + "?err=" + salesErrCode(err)
		if link != nil {
			q = "/sales/" + id + "?tab=timeline&from_task=" + url.QueryEscape(link.TaskID) + "&err=" + salesErrCode(err)
		}
		return c.Redirect(http.StatusSeeOther, q)
	}
	var link *model.WorkTask
	if tid := strings.TrimSpace(c.FormValue("from_task")); tid != "" && h.wbRepo != nil {
		t, err := h.wbRepo.GetTask(tid)
		if err == nil && t != nil {
			if strings.TrimSpace(t.SourceType) != "" {
				return replyErr(fmt.Errorf("이미 원본이 연결된 업무입니다"), t)
			}
			link = t
		}
	}
	createdBy := ctxString(c, "user_name")
	if err := h.repo.CreateActivity(a, createdBy, link); err != nil {
		return replyErr(err, link)
	}
	uid, name, on := stampOnBehalf(c, "", createdBy)
	_ = h.repo.StampActivityActedBy(a.ActivityID, uid, name, on)
	if wantsJSON(c) {
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true, "activity_id": a.ActivityID})
	}
	if strings.TrimSpace(c.Param("id")) == "" {
		return c.Redirect(http.StatusSeeOther, "/sales/activities?ok=activity")
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?ok=activity")
}

func (h *SalesHandler) ShowActivity(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	a, err := h.repo.GetActivity(c.Param("aid"))
	if err != nil || a == nil {
		return echo.ErrNotFound
	}
	embed := c.QueryParam("embed") == "1"
	return c.Render(http.StatusOK, "sales/activity_show.html", map[string]interface{}{
		"Title":    a.Title,
		"Active":   NavSales,
		"Activity": a,
		"Embed":    embed,
		"HideNav":  embed,
	})
}

func (h *SalesHandler) UpdateActivity(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	aid := strings.TrimSpace(c.Param("aid"))
	cur, err := h.repo.GetActivity(aid)
	if err != nil || cur == nil {
		return echo.ErrNotFound
	}
	if !canEditSalesActivity(c, cur.CreatedBy) {
		return echo.ErrForbidden
	}
	a := h.parseActivityForm(c)
	a.ActivityID = cur.ActivityID
	a.SalesID = cur.SalesID
	replyErr := func(err error) error {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "code": salesErrCode(err), "error": err.Error()})
		}
		back := salesReturnPath(c, "/sales/activities")
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		return c.Redirect(http.StatusSeeOther, back+sep+"err="+salesErrCode(err))
	}
	if err := h.repo.UpdateActivity(a); err != nil {
		return replyErr(err)
	}
	uid, name, on := stampOnBehalf(c, "", cur.CreatedBy)
	_ = h.repo.StampActivityActedBy(a.ActivityID, uid, name, on)
	if wantsJSON(c) {
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true, "activity_id": a.ActivityID})
	}
	return c.Redirect(http.StatusSeeOther, salesReturnPath(c, "/sales/"+cur.SalesID+"?ok=activity"))
}

func (h *SalesHandler) DeleteActivity(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	aid := strings.TrimSpace(c.Param("aid"))
	cur, err := h.repo.GetActivity(aid)
	if err != nil || cur == nil {
		return echo.ErrNotFound
	}
	if !canEditSalesActivity(c, cur.CreatedBy) {
		return echo.ErrForbidden
	}
	if err := h.repo.DeleteActivity(aid); err != nil {
		if wantsJSON(c) {
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "code": salesErrCode(err), "error": err.Error()})
		}
		back := salesReturnPath(c, "/sales/activities")
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		return c.Redirect(http.StatusSeeOther, back+sep+"err="+salesErrCode(err))
	}
	if wantsJSON(c) {
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true})
	}
	return c.Redirect(http.StatusSeeOther, salesReturnPath(c, "/sales/"+cur.SalesID+"?ok=deleted"))
}

func (h *SalesHandler) PartyHints(c echo.Context) error {
	if !canViewSales(c) {
		return echo.ErrForbidden
	}
	names, err := h.repo.ListCustomerPartyHintNames(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"names": []string{}})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"names": names})
}

func (h *SalesHandler) MoveActivity(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	aid := strings.TrimSpace(c.Param("aid"))
	group := salesActGroup(c.FormValue("group"))
	value := strings.TrimSpace(c.FormValue("value"))
	err := h.repo.MoveActivity(aid, group, value, ctxString(c, "user_name"))
	if wantsJSON(c) {
		if err != nil {
			code := salesErrCode(err)
			msg := querySalesErr(code)
			if msg == "" {
				msg = err.Error()
			}
			return c.JSON(http.StatusBadRequest, map[string]interface{}{"ok": false, "code": code, "error": msg})
		}
		return c.JSON(http.StatusOK, map[string]interface{}{"ok": true})
	}
	back := salesReturnPath(c, "/sales/activities?view=kanban&group="+group)
	if err != nil {
		sep := "?"
		if strings.Contains(back, "?") {
			sep = "&"
		}
		return c.Redirect(http.StatusSeeOther, back+sep+"err="+salesErrCode(err))
	}
	sep := "?"
	if strings.Contains(back, "?") {
		sep = "&"
	}
	if !strings.Contains(back, "ok=") {
		back += sep + "ok=moved"
	}
	return c.Redirect(http.StatusSeeOther, back)
}

func (h *SalesHandler) CreateParty(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := strings.TrimSpace(c.Param("id"))
	p := h.parsePartyForm(c)
	p.SalesID = id
	h.fillPartyFromUser(p)
	if err := h.repo.CreateParty(p, ctxString(c, "user_name")); err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&err="+salesErrCode(err))
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&ok=party")
}

func (h *SalesHandler) ReplaceParty(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := strings.TrimSpace(c.Param("id"))
	pid := strings.TrimSpace(c.Param("pid"))
	old, err := h.repo.GetParty(pid)
	if err != nil || old == nil || old.SalesID != id {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&err=party")
	}
	neu := h.parsePartyForm(c)
	h.fillPartyFromUser(neu)
	reason := strings.TrimSpace(c.FormValue("replaced_reason"))
	if err := h.repo.ReplaceParty(pid, neu, reason, ctxString(c, "user_name")); err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&err="+salesErrCode(err))
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&ok=replaced")
}

func (h *SalesHandler) LinkParty(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := strings.TrimSpace(c.Param("id"))
	pid := strings.TrimSpace(c.Param("pid"))
	old, err := h.repo.GetParty(pid)
	if err != nil || old == nil || old.SalesID != id {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&err=party")
	}
	if err := h.repo.LinkPartyContact(pid, c.FormValue("contact_id"), ctxString(c, "user_name")); err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&err="+salesErrCode(err))
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?tab=parties&ok=link")
}

func (h *SalesHandler) parsePartyForm(c echo.Context) *model.SalesParty {
	return &model.SalesParty{
		PartyType:  strings.TrimSpace(c.FormValue("party_type")),
		OrgName:    strings.TrimSpace(c.FormValue("org_name")),
		PersonName: strings.TrimSpace(c.FormValue("person_name")),
		Title:      strings.TrimSpace(c.FormValue("title")),
		Phone:      strings.TrimSpace(c.FormValue("phone")),
		Email:      strings.TrimSpace(c.FormValue("email")),
		PartyRole:  strings.TrimSpace(c.FormValue("party_role")),
		IsPrimary:  c.FormValue("is_primary") == "1",
		UserID:     strings.TrimSpace(c.FormValue("user_id")),
		ContactID:  strings.TrimSpace(c.FormValue("contact_id")),
		Note:       strings.TrimSpace(c.FormValue("note")),
	}
}

func (h *SalesHandler) fillPartyFromUser(p *model.SalesParty) {
	if p == nil || p.UserID == "" || h.userRepo == nil {
		return
	}
	u, err := h.userRepo.GetByID(p.UserID)
	if err != nil || u == nil {
		return
	}
	if strings.TrimSpace(p.PersonName) == "" {
		p.PersonName = u.FullName
	}
}

func (h *SalesHandler) SetContractAmount(c echo.Context) error {
	p, err := h.loadManagedSales(c)
	if err != nil {
		return err
	}
	id := p.SalesID
	amt := parseSalesAmount(c.FormValue("contract_amount"))
	at := strings.TrimSpace(c.FormValue("contracted_at"))
	if err := h.repo.SetContractAmount(id, amt, at, ctxString(c, "user_name")); err != nil {
		return c.Redirect(http.StatusSeeOther, "/contracts?err="+url.QueryEscape(err.Error()))
	}
	return c.Redirect(http.StatusSeeOther, "/contracts?ok=amount")
}

func (h *SalesHandler) FromTask(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	taskID := strings.TrimSpace(c.FormValue("task_id"))
	if taskID == "" {
		taskID = strings.TrimSpace(c.Param("id"))
	}
	back := "/workboard/tasks/" + taskID
	if h.wbRepo == nil {
		return c.Redirect(http.StatusSeeOther, back+"?err=sales")
	}
	t, err := h.wbRepo.GetTask(taskID)
	if err != nil || t == nil {
		return echo.ErrNotFound
	}
	if strings.TrimSpace(t.SourceType) != "" {
		return c.Redirect(http.StatusSeeOther, back+"?err=sales_linked")
	}
	a := h.parseActivityForm(c)
	a.SalesID = strings.TrimSpace(c.FormValue("sales_id"))
	if a.ActivityDate == "" {
		a.ActivityDate = t.WorkDate
	}
	if a.StartTime == "" {
		a.StartTime = t.StartTime
	}
	if a.DurationMin <= 0 {
		a.DurationMin = t.DurationMin
	}
	if a.Title == "" {
		a.Title = t.Title
	}
	if a.Content == "" {
		a.Content = t.Description
	}
	if a.OurMembers == "" {
		a.OurMembers = t.Assignee
	}
	if err := h.repo.CreateActivity(a, ctxString(c, "user_name"), t); err != nil {
		return c.Redirect(http.StatusSeeOther, back+"?err="+salesErrCode(err))
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+a.SalesID+"?ok=activity")
}

func (h *SalesHandler) parseActivityForm(c echo.Context) *model.SalesActivity {
	dur, _ := strconv.Atoi(strings.TrimSpace(c.FormValue("duration_min")))
	if dur <= 0 {
		dur = 30
	}
	return &model.SalesActivity{
		ActivityDate:   strings.TrimSpace(c.FormValue("activity_date")),
		StartTime:      strings.TrimSpace(c.FormValue("start_time")),
		DurationMin:    dur,
		ActivityType:   strings.TrimSpace(c.FormValue("activity_type")),
		ActivityMethod: strings.TrimSpace(c.FormValue("activity_method")),
		Title:          strings.TrimSpace(c.FormValue("title")),
		Content:        strings.TrimSpace(c.FormValue("content")),
		Place:          strings.TrimSpace(c.FormValue("place")),
		OurMembers:     strings.TrimSpace(c.FormValue("our_members")),
		Counterparts:   strings.TrimSpace(c.FormValue("counterparts")),
		NextAction:     strings.TrimSpace(c.FormValue("next_action")),
		NextActionDate: strings.TrimSpace(c.FormValue("next_action_date")),
		SiteCustomerID: strings.TrimSpace(c.FormValue("site_customer_id")), // 95-236
		PackageID:      strings.TrimSpace(c.FormValue("package_id")),       // 95-264
		PlanID:         strings.TrimSpace(c.FormValue("plan_id")),
	}
}

func stageLabel(def *model.SalesStageDef, code string) string {
	if def != nil && def.Label != "" {
		return def.Label
	}
	return code
}

func parseSalesAmount(s string) int {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	s = strings.TrimSuffix(s, "원")
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	if n < 0 {
		return 0
	}
	return n
}

func (h *SalesHandler) CreateMemo(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	m := &model.SalesMemo{
		SalesID:    id,
		Content:    strings.TrimSpace(c.FormValue("content")),
		AuthorID:   ctxString(c, "user_id"),
		AuthorName: ctxString(c, "user_name"),
	}
	if err := h.repo.CreateMemo(m); err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=memo")
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?ok=memo")
}

func (h *SalesHandler) DeleteMemo(c echo.Context) error {
	if !canWriteSales(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	if err := h.repo.DeleteMemo(c.Param("mid"), id); err != nil {
		return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?err=memo")
	}
	return c.Redirect(http.StatusSeeOther, "/sales/"+id+"?ok=memo")
}

func salesErrCode(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "실패 사유") || strings.Contains(msg, "실주할") {
		return "lost"
	}
	if strings.Contains(msg, "되돌릴") {
		return "reason"
	}
	if strings.Contains(msg, "교체 사유") {
		return "replace"
	}
	if strings.Contains(msg, "수주") {
		return "won"
	}
	if strings.Contains(msg, "원본") || strings.Contains(msg, "연결") {
		return "sales_linked"
	}
	if strings.Contains(msg, "관계자") || strings.Contains(msg, "기관명") || strings.Contains(msg, "담당자") {
		return "party"
	}
	if strings.Contains(msg, "활동") || strings.Contains(msg, "날짜") || strings.Contains(msg, "활동 유형") {
		return "activity"
	}
	return "stage"
}

func querySalesErr(code string) string {
	switch code {
	case "reason":
		return "단계를 되돌릴 때는 사유가 필요합니다."
	case "lost":
		return "실주할 때는 실패 사유가 필요합니다."
	case "won":
		return "수주로 넘기려면 사업명·고객·시기·금액을 모두 확정해야 합니다."
	case "activity":
		return "활동을 저장할 수 없습니다. 날짜를 확인하세요."
	case "sales_linked":
		return "이미 원본이 연결된 업무입니다."
	case "replace":
		return "관계자를 바꿀 때는 사유가 필요합니다. 옛 사람은 지우지 않습니다."
	case "party":
		return "관계자를 저장할 수 없습니다. 이름 또는 기관명을 확인하세요."
	case "stage":
		return "단계를 바꿀 수 없습니다."
	case "delete_reason":
		return "삭제할 때는 사유가 필요합니다."
	case "delete_promoted":
		return "계약(사업관리)이 연결돼 있어 지울 수 없습니다"
	case "notfound":
		return "영업 사업을 찾을 수 없습니다."
	case "not_contracted":
		return "계약이 완료된 건만 계약으로 전환할 수 있습니다."
	case "supply":
		return "단품 납품은 영업에서 종료합니다. 계약으로 전환하지 않습니다. 구축으로 바꾸면 전환할 수 있습니다."
	case "already_promoted":
		return "이미 계약으로 전환된 영업 사업입니다."
	case "promoted_unlinked":
		return "전환 기록은 있으나 사업관리 연결이 없습니다. 관리자에게 문의하세요."
	default:
		return ""
	}
}

// planSiteOption 작업 계획 대상 사이트 선택용(제외되지 않은 등록 사이트).
type planSiteOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func planSiteOptions(sites []model.SalesSite) []planSiteOption {
	out := make([]planSiteOption, 0, len(sites))
	for _, s := range sites {
		if s.Excluded {
			continue
		}
		out = append(out, planSiteOption{ID: s.CustomerID, Name: s.Name})
	}
	return out
}
