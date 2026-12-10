package handler

import (
	"database/sql"
	"encoding/json"
	"html/template"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/audit"
	"customer-support/internal/backup"
	"customer-support/internal/config"
	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service"
	"customer-support/internal/service/approval"
	"customer-support/internal/service/leaveapp"
)

type Handler struct {
	Customer       *CustomerHandler
	Space          *SpaceHandler
	Contact        *ContactHandler
	ContactHistory *ContactHistoryHandler
	Asset          *AssetHandler
	ProductGroup   *ProductGroupHandler
	ItemTemplate   *WorkItemTemplateHandler
	SWDetail       *SWDetailHandler
	Relation       *RelationHandler
	AS             *ASHandler
	Work           *WorkHandler
	Workboard      *WorkboardHandler
	Meeting        *MeetingHandler
	Stats          *StatsHandler
	WorkStatus     *WorkStatusHandler
	Analysis       *AnalysisHandler
	Code           *CodeHandler
	Attachment     *AttachmentHandler
	Backup         *BackupHandler
	DataReset      *DataResetHandler
	Holiday        *HolidayHandler
	Auth           *AuthHandler
	Maintenance    *MaintenanceHandler
	Project        *ProjectHandler
	Sales          *SalesHandler
	Quotes         *QuotesHandler
	Orders         *OrdersHandler
	Items          *ItemsHandler
	AdminWork      *AdminWorkHandler
	Integration    *IntegrationHandler
	System         *SystemHandler
	Org            *OrgHandler
	Mail           *MailAdminHandler
	Notify         *NotifyAdminHandler
	Approval       *ApprovalSettingsHandler
	Leave          *LeaveHandler
	WorkGroup      *WorkGroupHandler
	Coop           *CoopHandler
	Exec           *ExecHandler
	notices        *assignNoticeHook
	help           *repository.LoginHelpRepo

	customerRepo *repository.CustomerRepo
	asRepo       *repository.ASRepo
	workBoard    *repository.WorkBoardRepo
	assetRepo    *repository.AssetRepo
	attachRepo   *repository.AttachmentRepo
	statsRepo    *repository.StatsRepo
}

func New(db *sql.DB) *Handler {
	audit.Init(db)
	customerRepo := repository.NewCustomerRepo(db)
	contactRepo := repository.NewContactRepo(db)
	contactHistRepo := repository.NewContactHistoryRepo(db)
	asRepo := repository.NewASRepo(db)
	asProcessRepo := repository.NewASProcessRepo(db)
	asWorkRepo := repository.NewASWorkRepo(db)
	assetRepo := repository.NewAssetRepo(db)
	spaceRepo := repository.NewSpaceRepo(db)
	codeRepo := repository.NewCodeRepo(db)
	relationRepo := repository.NewRelationRepo(db)
	swDetailRepo := repository.NewSWDetailRepo(db)
	attachRepo := repository.NewAttachmentRepo(db)
	userRepo := repository.NewUserRepo(db)
	maintRepo := repository.NewMaintenanceRepo(db)
	statsRepo := repository.NewStatsRepo(db)
	workBoardRepo := repository.NewWorkBoardRepo(db)

	holidayRepo := repository.NewHolidayRepo(db)
	service.SetHolidayCalendar(service.NewCalendar(holidayRepo))
	service.SetStaffLeaves(repository.NewStaffLeaveRepo(db))
	jwtSecret := []byte("cs-system-jwt-secret-2026")
	settingsRepo := repository.NewSettingsRepo(db)
	unlockRepo := repository.NewASUnlockRepo(db)
	attachH := &AttachmentHandler{
		repo: attachRepo, asRepo: asRepo, unlockRepo: unlockRepo, uploadDir: "data/uploads",
		wbRepo: repository.NewWBRepo(db),
	}

	wbH := NewWorkboardHandler(
		repository.NewWBRepo(db), userRepo, customerRepo, contactRepo, codeRepo,
		asRepo, maintRepo,
		settingsRepo, repository.NewASUnlockRepo(db),
	)
	wbH.attach = attachH
	wbH.assign = repository.NewAssignmentRepo(db)
	bindCollabLookups(wbH.assign)
	wbH.salesRepo = repository.NewSalesRepo(db)
	wbH.workBoard = workBoardRepo
	wbH.groups = repository.NewWorkGroupRepo(db)
	wbH.itemTpl = repository.NewItemTemplateRepo(db)
	if m, err := repository.NewRolePermRepo(db).Load(); err == nil {
		model.SetAccessOverrides(m)
	}
	authH := &AuthHandler{
		userRepo: userRepo, orgRepo: repository.NewOrgRepo(db), settingsRepo: settingsRepo,
		adminUnlock: repository.NewAdminUnlockRepo(db), helpRepo: repository.NewLoginHelpRepo(db),
		accounts: repository.NewAccountRepo(db),
		wbRepo:   repository.NewWBRepo(db), db: db, cfg: config.Load(), jwtSecret: jwtSecret, uploadDir: attachH.uploadDir,
	}
	noticeHook := newAssignNoticeHook(repository.NewAssignNoticeRepo(db), userRepo)
	noticeHook.groups = repository.NewWorkGroupRepo(db)
	wbH.notices = noticeHook
	aprEng := &approval.Engine{DB: db}
	leaveSvc := leaveapp.New(db, aprEng)
	aprEng.Hooks = leaveSvc
	leaveSvc.DocDir = filepath.Join(dataDirFromEnv(), "leave_docs") // 95-235: 정적 공개(/uploads) 밖
	projectRepo := repository.NewProjectRepo(db)
	meetH := NewMeetingHandler(workBoardRepo, statsRepo, userRepo, asRepo, repository.NewOrgRepo(db))
	meetH.projects = projectRepo
	statsH := NewStatsHandler(statsRepo, userRepo, repository.NewWBRepo(db), workBoardRepo, maintRepo)
	statsH.projects = projectRepo

	h := &Handler{
		Customer: &CustomerHandler{
			repo:        customerRepo,
			assetRepo:   assetRepo,
			contactRepo: contactRepo,
			asRepo:      asRepo,
			salesRepo:   repository.NewSalesRepo(db),
		},
		Space: &SpaceHandler{repo: spaceRepo, customerRepo: customerRepo},
		Contact: &ContactHandler{
			repo: contactRepo, customerRepo: customerRepo,
			histRepo: contactHistRepo, codeRepo: codeRepo,
		},
		ContactHistory: &ContactHistoryHandler{
			repo: contactHistRepo, contactRepo: contactRepo, customerRepo: customerRepo,
		},
		Asset: &AssetHandler{
			repo: assetRepo, customerRepo: customerRepo, codeRepo: codeRepo, attachRepo: attachRepo,
			wbRepo: repository.NewWBRepo(db), spaceRepo: spaceRepo,
			groups: repository.NewProductGroupRepo(db),
		},
		ProductGroup: &ProductGroupHandler{repo: repository.NewProductGroupRepo(db)},
		ItemTemplate: &WorkItemTemplateHandler{
			repo:     repository.NewItemTemplateRepo(db),
			codeRepo: codeRepo,
			orgs:     repository.NewOrgRepo(db),
		},
		SWDetail: &SWDetailHandler{repo: swDetailRepo},
		Relation: &RelationHandler{repo: relationRepo, customerRepo: customerRepo, codeRepo: codeRepo},
		AS: &ASHandler{
			db:   db,
			repo: asRepo, processRepo: asProcessRepo, workRepo: asWorkRepo,
			wbRepo:       repository.NewWBRepo(db),
			settingsRepo: settingsRepo,
			unlockRepo:   unlockRepo,
			customerRepo: customerRepo, assetRepo: assetRepo,
			contactRepo: contactRepo, codeRepo: codeRepo,
			userRepo: userRepo, relationRepo: relationRepo,
			attachRepo: attachRepo,
			attach:     attachH,
			kwRepo:     repository.NewASKeywordRepo(db),
			notices:    noticeHook,
			maintRepo:  maintRepo,
			partsRepo:  repository.NewASPartsUsedRepo(db),
			itemRepo:   repository.NewSalesItemRepo(db),
			groups:     repository.NewWorkGroupRepo(db),
			setRepo:    repository.NewASActionSetRepo(db),
		},
		Work:       NewWorkHandler(workBoardRepo, asRepo, maintRepo, repository.NewWBRepo(db), userRepo, customerRepo),
		Workboard:  wbH,
		Meeting:    meetH,
		Stats:      statsH,
		WorkStatus: NewWorkStatusHandler(repository.NewWBRepo(db), userRepo, holidayRepo, repository.NewSalesRepo(db)),
		Analysis:   &AnalysisHandler{db: db},
		Code:       &CodeHandler{repo: codeRepo},
		Attachment: attachH,
		Backup: &BackupHandler{
			cfg:        backup.Config{DataDir: dataDirFromEnv(), DB: db},
			projects:   repository.NewProjectRepo(db),
			settings:   settingsRepo,
			importRepo: repository.NewASImportRepo(db),
			customers:  customerRepo,
			codes:      codeRepo,
		},
		DataReset: &DataResetHandler{
			cfg:  backup.Config{DataDir: dataDirFromEnv(), DB: db},
			auth: authH,
			orgs: repository.NewOrgRepo(db),
		},
		Auth: authH,
		Holiday: &HolidayHandler{
			repo: holidayRepo, leave: repository.NewStaffLeaveRepo(db),
			users: userRepo, auth: authH, api: service.NewHolidayAPIClient(),
		},
		Maintenance: &MaintenanceHandler{
			repo: maintRepo, customerRepo: customerRepo, userRepo: userRepo,
			wbRepo: repository.NewWBRepo(db), settingsRepo: settingsRepo,
			holidayRepo: holidayRepo, notices: noticeHook,
			groups:    repository.NewWorkGroupRepo(db),
			orgs:      repository.NewOrgRepo(db),
			assetRepo: assetRepo,
			dataDir:   dataDirFromEnv(),
		},
		Project: func() *ProjectHandler {
			ph := NewProjectHandler(
				repository.NewProjectRepo(db), repository.NewWBRepo(db),
				customerRepo, contactRepo, codeRepo, assetRepo, userRepo,
			)
			ph.pe = repository.NewProjectEquipRepo(db)
			ph.orgs = repository.NewOrgRepo(db)
			ph.settings = settingsRepo
			ph.siteUnlock = repository.NewASUnlockRepo(db)
			return ph
		}(),
		Sales: func() *SalesHandler {
			sh := NewSalesHandler(
				repository.NewSalesRepo(db), repository.NewProjectRepo(db), repository.NewWBRepo(db),
				customerRepo, contactRepo, userRepo, codeRepo,
			)
			sh.orgs = repository.NewOrgRepo(db)
			sh.quoteRepo = repository.NewQuoteRepo(db)
			sh.itemRepo = repository.NewSalesItemRepo(db)
			sh.settings = settingsRepo
			sh.db = db
			return sh
		}(),
		Quotes: NewQuotesHandler(
			repository.NewQuoteRepo(db), repository.NewSalesItemRepo(db), repository.NewSalesRepo(db),
			userRepo, settingsRepo, repository.NewOrderRepo(db),
		),
		Orders: NewOrdersHandler(
			repository.NewOrderRepo(db), repository.NewQuoteRepo(db), repository.NewSalesRepo(db), attachRepo,
		),
		Items:       NewItemsHandler(repository.NewSalesItemRepo(db), customerRepo, repository.NewQuoteRepo(db)),
		AdminWork:   NewAdminWorkHandler(repository.NewWBRepo(db), userRepo, customerRepo, codeRepo, assetRepo),
		Org:         NewOrgHandler(db, repository.NewOrgRepo(db), authH, settingsRepo, userRepo, dataDirFromEnv()),
		Integration: NewIntegrationHandler(customerRepo, contactRepo, codeRepo),
		System:      &SystemHandler{db: db, auth: authH, uploadDir: attachH.uploadDir},
		Mail:        &MailAdminHandler{db: db, cfg: authH.cfg},
		Notify:      &NotifyAdminHandler{db: db, cfg: authH.cfg, settings: settingsRepo},
		Approval:    &ApprovalSettingsHandler{eng: aprEng},
		Leave:       &LeaveHandler{svc: leaveSvc, eng: aprEng},
		WorkGroup:   NewWorkGroupHandler(repository.NewWorkGroupRepo(db), userRepo),
		Coop: NewCoopHandler(
			repository.NewCoopRepo(db), userRepo, repository.NewOrgRepo(db),
			repository.NewProjectRepo(db), repository.NewWorkGroupRepo(db), attachH.uploadDir,
			db, settingsRepo,
		),
		Exec: NewExecHandler(repository.NewOrgRepo(db), repository.NewExecDashRepo(
			repository.NewOrgRepo(db), workBoardRepo, userRepo, repository.NewStaffLeaveRepo(db),
		)),

		customerRepo: customerRepo,
		asRepo:       asRepo,
		workBoard:    workBoardRepo,
		assetRepo:    assetRepo,
		attachRepo:   attachRepo,
		statsRepo:    statsRepo,
		notices:      noticeHook,
		help:         repository.NewLoginHelpRepo(db),
	}
	h.Work.notices = noticeHook
	h.AdminWork.notices = noticeHook
	h.Sales.attach = attachH
	attachH.salesRepo = repository.NewSalesRepo(db)
	h.Meeting.asH = h.AS
	h.Meeting.leave = h.Leave
	h.Meeting.coop = h.Coop.repo
	h.Meeting.leaves = repository.NewStaffLeaveRepo(db)
	h.Meeting.wb = repository.NewWBRepo(db)
	h.Meeting.groups = repository.NewWorkGroupRepo(db)
	h.Project.salesRepo = repository.NewSalesRepo(db)
	h.Project.backup = backup.Config{DataDir: dataDirFromEnv(), DB: db}
	h.Stats.dataDir = dataDirFromEnv()
	bindSchemaDB(db)
	setKeywordIndexStats(func() map[string]int {
		return map[string]int{
			"as_keyword_links": asRepo.KeywordLinkCount(),
			"as_receipts":      asRepo.ReceiptCount(),
		}
	})
	fillApprovalNavBadges = func(c echo.Context, data map[string]interface{}) {
		if h.Leave == nil || h.Leave.eng == nil || currentUserID(c) == "" {
			return
		}
		items, err := h.Leave.eng.ListInbox(currentOrg(c), currentUserID(c), "")
		if err == nil {
			data["ApprovalPendingCount"] = len(items)
		}
		if h.Leave.svc == nil {
			return
		}
		mine, err := h.Leave.svc.ListMine(currentOrg(c), currentUserID(c))
		if err != nil {
			return
		}
		n := 0
		for _, it := range mine {
			if it.Status == approval.StatusInProgress {
				n++
			}
		}
		data["LeavePendingCount"] = n
		if h.Coop != nil && currentUserID(c) != "" {
			a := coopActor(c)
			if h.Coop.repo.CanInbox(a, a.HomeOrg()) {
				data["CoopInboxOK"] = true
				data["CoopInboxCount"] = h.Coop.repo.InboxCount(a)
			}
		}
	}
	bindASFlashHandler(h.AS)
	h.Workboard.asH = h.AS
	return h
}

const pathSalesDashboard = "/sales/dashboard"

// isSalesHomeRedirect 영업 첫 화면은 영업 대시보드다. §73
func isSalesHomeRedirect(c echo.Context) bool {
	if c == nil || c.Request() == nil || c.Request().URL == nil {
		return false
	}
	if c.Request().URL.Path != "/" {
		return false
	}
	if strings.TrimSpace(c.QueryParam("home")) == "tech" {
		return false
	}
	if currentRole(c) != model.RoleSales {
		return false
	}
	return canViewSales(c)
}

func redirectSalesHome(c echo.Context) error {
	if c.Request().Header.Get("HX-Request") == "true" {
		c.Response().Header().Set("HX-Redirect", pathSalesDashboard)
		return c.NoContent(http.StatusOK)
	}
	return c.Redirect(http.StatusFound, pathSalesDashboard)
}

func (h *Handler) Dashboard(c echo.Context) error {
	role := ctxString(c, "role")
	if role == "" {
		return redirectLogin(c)
	}
	if currentRole(c) == model.RoleCLevel && strings.TrimSpace(c.QueryParam("view_org_id")) == "" {
		return c.Redirect(http.StatusSeeOther, "/exec")
	}
	if isSalesHomeRedirect(c) {
		return redirectSalesHome(c)
	}
	userName := ctxString(c, "user_name")
	username := ctxString(c, "username")
	userID := identityUserID(c)
	mineKeys := identityKeys(c)
	if len(mineKeys) == 0 {
		mineKeys = []string{userName, username}
	}

	role = model.NormalizeRole(role)

	mineUID, mineK := "", []string(nil)
	mine := false
	teamScope := strings.TrimSpace(c.QueryParam("scope")) == "team"
	if model.IsKnownRole(role) && !teamScope {
		mineUID, mineK = userID, mineKeys
		mine = true
	}

	stats, todayList, delayedList, pendingList, unassignedList, err := h.workBoard.DashHomeOrg(mineUID, mineK, currentOrg(c), 10, 8, 8, 8)
	if err != nil {
		return err
	}

	var teamDelayed []model.WorkListItem
	if mine && (model.IsAdminGrade(role) || role == model.RoleSupport) {
		teamDelayed, _ = h.workBoard.ListBucketOrg(model.WorkBucketDelayed, "", nil, currentOrg(c), 8)
	}

	now := time.Now()
	var weekReview model.WeekReview
	showWeekReview := false
	if mine && weekReviewShouldShow(now, weekReviewCookieValue(c)) {
		weekReview = loadWeekReview(h.workBoard, mineUID, mineK, now)
		showWeekReview = true
	}
	metricsBase := metricsViewData(h.statsRepo)
	lb := parseLookback(c, metricsBase, now)
	model.ApplyDashboardChartView(&lb)
	var weekKPI model.StatsKPICard
	seriesJSON := []byte("[]")
	if h.statsRepo != nil {
		fromIncl, toIncl := lookbackTimes(lb, now)
		cols := repository.BuildStatsRangeColumns(fromIncl, toIncl)
		f := statsOrgFilter(c, model.StatsMeetingFilter{Scope: model.StatsScopeTeam})
		// FillPeriodOverview 는 회의 요약·통계 화면용. 대시보드는 KPI·차트만 쓴다.
		weekKPI, _ = h.statsRepo.LoadStatsKPI(model.StatsViewRange, cols, f)
		applyPlanningToKPI(h.workBoard, &weekKPI)
		if series, err := h.statsRepo.LoadStatsChartSeriesWindow(lb.View, fromIncl, toIncl, f); err == nil {
			if b, err := json.Marshal(series); err == nil {
				seriesJSON = b
			}
		}
	}
	var missingComplete repository.MissingCompleteDates
	if h.workBoard != nil {
		missingComplete, _ = h.workBoard.CountMissingCompleteDates()
	}

	showAssignee := !mine && (model.IsAdminGrade(role) || role == model.RoleSupport)
	canToggleTeam := model.IsAdminGrade(role) || role == model.RoleSupport || role == model.RoleSales
	canAssign := canWriteWorkboard(c)
	teamAssigned := canAssign && strings.TrimSpace(c.QueryParam("assigned")) == "org"
	var todayAssigned []model.WorkListItem
	if h.workBoard != nil {
		todayAssigned, _ = h.workBoard.CollectTodayAssigned(currentOrg(c), mineUID, mineK, teamAssigned)
	}
	data := map[string]interface{}{
		"Title":             "대시보드",
		"Active":            NavDashboard,
		"Role":              role,
		"RoleLabel":         model.RoleLabel(role),
		"DisplayName":       userName,
		"LoginID":           username,
		"WorkStats":         stats,
		"WeekKPI":           weekKPI,
		"Lookback":          lb,
		"LookbackQS":        template.URL(lb.PeriodQueryValues()),
		"LookbackViewID":    "dashLookbackView",
		"LookbackHideView":  true,
		"ChartBucketNote":   model.ChartBucketNote(lb.View),
		"SeriesJSON":        template.JS(string(seriesJSON)),
		"VisitTarget":       model.StatsVisitTargetDays,
		"VisitLeadHint":     model.StatsVisitLeadHint,
		"VisitToDoneHint":   model.StatsVisitToDoneHint,
		"CompleteLeadHint":  model.StatsCompleteLeadHint,
		"BusinessDaysHint":  model.StatsBusinessDaysHint,
		"MetricScopeAS":     model.StatsMetricScopeASOnly,
		"MetricScopeCounts": model.StatsMetricScopeCounts,
		"CompleteTarget":    model.StatsCompleteTargetDays,
		"OpenHref":          "/work/all",
		"TodayHref":         "/work",
		"DelayedHref":       workAllURL("", "delayed"),
		"CompletedHref":     workAllURL("", workStatusComplete),
		"PendingHref":       workAllURL("", workStatusWaiting),
		"UnassignedHref":    workAllURL(workAssigneeNone, ""),
		"UnplannedHref":     planUnplannedURL(mine, role, ""),
		"UpcomingDays":      model.RecurrenceUpcomingDays,
		"MetricsBaseDate":   metricsBase,
		"TodayList":         todayList,
		"DelayedList":       delayedList,
		"PendingList":       pendingList,
		"UnassignedList":    unassignedList,
		"TodayAssigned":     todayAssigned,
		"TeamAssigned":      teamAssigned,
		"CanAssignWork":     canAssign,
		"AssignedOrgHref":   "/?assigned=org",
		"AssignedMineHref":  "/",
		"AssignOpenHref":    "/?assign=1",
		"TeamDelayedList":   teamDelayed,
		"ShowAssignee":      showAssignee,
		"ScopeMine":         mine,
		"CanToggleTeam":     canToggleTeam,
		"TeamScopeHref":     "/?scope=team",
		"MineScopeHref":     "/",
		"ShowWeekReview":    showWeekReview,
		"WeekReviewLine":    weekReview.Line(),
		"MissingComplete":   missingComplete,
	}

	switch role {
	case model.RoleVisionAdmin, model.RoleOrgAdmin:
		data["QuickLinks"] = []dashLink{
			{Href: "/as/new", Label: "AS 접수", Tone: "blue"},
			{Href: "/work", Label: "오늘 예정", Tone: "sky"},
			{Href: workAllURL(workAssigneeNone, ""), Label: "미배정", Tone: "amber"},
			{Href: "/maintenance", Label: "정기점검", Tone: "slate"},
			{Href: "/as", Label: "AS 목록", Tone: "indigo"},
		}
	case model.RoleSupport:
		data["QuickLinks"] = []dashLink{
			{Href: "/as/new", Label: "AS 접수", Tone: "blue"},
			{Href: "/work", Label: "오늘 예정", Tone: "sky"},
			{Href: workAllURL(workAssigneeNone, ""), Label: "미배정", Tone: "amber"},
			{Href: "/as", Label: "AS 목록", Tone: "indigo"},
			{Href: "/customers", Label: "고객현황", Tone: "green"},
		}
	case model.RoleTech:
		data["QuickLinks"] = []dashLink{
			{Href: "/work", Label: "오늘 예정", Tone: "sky"},
			{Href: workAllURL("", "delayed"), Label: "지연 업무", Tone: "red"},
			{Href: "/work/all", Label: "내 전체 업무", Tone: "yellow"},
			{Href: "/as/new", Label: "AS 접수", Tone: "blue"},
			{Href: "/assets", Label: "설치자산", Tone: "purple"},
		}
	case model.RoleSales:
		data["QuickLinks"] = []dashLink{
			{Href: "/sales", Label: "영업 사업", Tone: "blue"},
			{Href: "/sales/activities", Label: "영업 활동", Tone: "sky"},
			{Href: "/customers", Label: "고객현황", Tone: "green"},
		}
	}
	if links, ok := data["QuickLinks"].([]dashLink); ok && !canReceiveAS(c) {
		filtered := make([]dashLink, 0, len(links))
		for _, l := range links {
			if strings.HasPrefix(l.Href, "/as/new") {
				continue
			}
			filtered = append(filtered, l)
		}
		data["QuickLinks"] = filtered
	}

	if mine && !viewGroupInclude(c) {
		todayList = filterPersonalOnlyWork(todayList, userID, mineKeys)
		delayedList = filterPersonalOnlyWork(delayedList, userID, mineKeys)
		pendingList = filterPersonalOnlyWork(pendingList, userID, mineKeys)
		todayAssigned = filterPersonalOnlyWork(todayAssigned, userID, mineKeys)
		data["TodayList"] = todayList
		data["DelayedList"] = delayedList
		data["PendingList"] = pendingList
		data["TodayAssigned"] = todayAssigned
	}
	return c.Render(200, "dashboard.html", attachViewGroup(c, data))
}

type dashLink struct {
	Href  string
	Label string
	Tone  string
}

func roleLabelText(role string) string {
	return model.RoleLabel(role)
}
