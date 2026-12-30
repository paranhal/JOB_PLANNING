package handler

import (
	"errors"
	"log"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/audit"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type WorkboardHandler struct {
	repo         *repository.WBRepo
	assign       *repository.AssignmentRepo // 95-225 업무 배정
	userRepo     *repository.UserRepo
	customerRepo *repository.CustomerRepo
	contactRepo  *repository.ContactRepo
	codeRepo     *repository.CodeRepo
	asRepo       *repository.ASRepo
	mntRepo      *repository.MaintenanceRepo
	settingsRepo *repository.SettingsRepo
	unlockRepo   *repository.ASUnlockRepo
	attach       *AttachmentHandler
	salesRepo    *repository.SalesRepo
	workBoard    *repository.WorkBoardRepo
	notices      *assignNoticeHook
	groups       *repository.WorkGroupRepo
	asH          *ASHandler
	itemTpl      *repository.ItemTemplateRepo
}

func NewWorkboardHandler(
	repo *repository.WBRepo,
	userRepo *repository.UserRepo,
	customerRepo *repository.CustomerRepo,
	contactRepo *repository.ContactRepo,
	codeRepo *repository.CodeRepo,
	asRepo *repository.ASRepo,
	mntRepo *repository.MaintenanceRepo,
	settingsRepo *repository.SettingsRepo,
	unlockRepo *repository.ASUnlockRepo,
) *WorkboardHandler {
	return &WorkboardHandler{
		repo: repo, userRepo: userRepo,
		customerRepo: customerRepo, contactRepo: contactRepo, codeRepo: codeRepo,
		asRepo: asRepo, mntRepo: mntRepo,
		settingsRepo: settingsRepo, unlockRepo: unlockRepo,
	}
}

func (h *WorkboardHandler) Index(c echo.Context) error {
	u := "/workboard/board"
	if q := strings.TrimSpace(c.QueryString()); q != "" {
		u += "?" + q
	}
	return c.Redirect(http.StatusSeeOther, u)
}

func (h *WorkboardHandler) Kanban(c echo.Context) error {
	if strings.TrimSpace(c.QueryParam("unit")) == "occurrence" {
		return h.occurrenceKanban(c)
	}
	data, err := h.boardData(c, "kanban")
	if err != nil {
		return err
	}
	attachLiveWorkData(data, h, c, nil)
	return c.Render(http.StatusOK, "workboard/kanban.html", data)
}

func (h *WorkboardHandler) occurrenceKanban(c echo.Context) error {
	parentID := strings.TrimSpace(c.QueryParam("parent"))
	today := time.Now().Format(dateLayout)
	cols := map[string][]model.WorkTask{
		"scheduled":   {},
		"in_progress": {},
		"hold":        {},
		"complete":    {},
	}
	if parentID != "" {
		ch, _ := h.repo.ListChildren(parentID)
		for _, t := range ch {
			if t.RecurrenceRole != model.RecurrenceRoleOccurrence {
				continue
			}
			st := model.NormalizeOccurrenceStatus(model.OccurrenceStatusForDisplay(t, today))
			switch st {
			case model.OccurrenceComplete:
				cols["complete"] = append(cols["complete"], t)
			case model.OccurrenceInProgress:
				cols["in_progress"] = append(cols["in_progress"], t)
			case model.OccurrenceHold, model.OccurrenceDeferred:
				cols["hold"] = append(cols["hold"], t)
			default:
				cols["scheduled"] = append(cols["scheduled"], t)
			}
		}
	}
	data := map[string]interface{}{
		"Title":          "실행 회차 칸반",
		"Active":         NavWorkPlan,
		"OccurrenceUnit": true,
		"OccScheduled":   cols["scheduled"],
		"OccInProgress":  cols["in_progress"],
		"OccHold":        cols["hold"],
		"OccComplete":    cols["complete"],
		"CanWrite":       canWriteWorkboard(c),
		"ParentID":       parentID,
	}
	attachLiveWorkData(data, h, c, nil)
	return c.Render(http.StatusOK, "workboard/kanban.html", data)
}

func (h *WorkboardHandler) List(c echo.Context) error {
	data, err := h.boardData(c, "list")
	if err != nil {
		return err
	}
	if cards, ok := data["Tasks"].([]model.WorkTask); ok {
		h.fillCategoryMarks(cards)
	}
	return c.Render(http.StatusOK, "workboard/list.html", data)
}

// 업무 등록 화면의 기간 단위
const (
	regViewDay   = "day"
	regViewWeek  = "week"
	regViewMonth = "month"
)

const (
	workdayStartHour = 7
	workdayEndHour   = 20
	dateLayout       = "2006-01-02"
)

// RegisterColumn 일정표의 세로 열. 일간은 1개, 주간은 요일 7개, 월간은 주차별로 만든다.
type RegisterColumn struct {
	Label       string // 월 / 7/1주
	Sub         string // 8/4
	Date        string // 이 열에 카드를 놓았을 때 배치될 날짜
	From        string // 열이 포함하는 기간 (월간은 한 주)
	To          string
	IsToday     bool
	IsOffDay    bool // 근무일이 아님
	IsSunday    bool
	IsSaturday  bool
	HolidayName string
	HolidayKind string
	DateTitle   string
	DayClass    string
	CellClass   string
	DayStyle    string
	CellStyle   string
	Leaves      LeaveBadgeGroup
}

// RegisterCell 일정표 한 칸 (열 × 시각)
type RegisterCell struct {
	Column  int
	Date    string
	Time    string
	IsToday bool
	Cards   []model.WBCard
}

// RegisterRow 일정표 한 줄 (15분)
type RegisterRow struct {
	Time   string
	IsHour bool
	Cells  []RegisterCell
}

// Register 업무 등록 화면 — 왼쪽 15분 단위 일정표(07:00~20:00)에
// 오른쪽 AS·정기점검·행정관련 업무 카드를 끌어다 배치한다.
func (h *WorkboardHandler) Register(c echo.Context) error {
	view := strings.TrimSpace(c.QueryParam("view"))
	if view != regViewWeek && view != regViewMonth {
		view = regViewDay
	}

	today := time.Now().Format(dateLayout)
	base, err := time.ParseInLocation(dateLayout, strings.TrimSpace(c.QueryParam("date")), time.Local)
	if err != nil {
		base = time.Now()
	}
	base = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, time.Local)

	period := buildRegisterPeriod(view, base, today)
	org := currentOrg(c)

	// 정기점검 방문 ↔ work_tasks 동기화(보이는 기간+여유만).
	syncFrom, syncTo := registerSyncWindow(period.From, period.To)
	h.syncMaintenanceTasks(syncFrom, syncTo, org)

	// 예정일이 있는 미배치 업무를 해당 날짜 07:00부터 차례로 올린다.
	// 지난날 잠금이 켜진 경우에만 오늘 이후만 자동 배치한다.
	if c.QueryParam("auto") != "0" {
		autoFrom := period.From
		if registerPastDayLockEnabled && autoFrom < today {
			autoFrom = today
		}
		if autoFrom <= period.To {
			if _, err := h.autoPlacePlanned(autoFrom, period.To, org); err != nil {
				return err
			}
		}
	}

	placed, err := h.repo.ListTasksBetweenForOrg(period.From, period.To, org)
	if err != nil {
		return err
	}
	// 시각 미기재 확정 건도 일정표에 보이도록 표시용 시각만 채운다.
	placed = append(placed, h.assignCardTasks(period.From, period.To, org)...) // 95-225 수락한 배정 카드
	placed = ensureTimelineDisplayTimes(placed)
	h.attachProjectWorkSites(placed)

	scope := resolveBoardScope(c)
	role := scope.Role
	roleUnresolved := scope.RoleUnresolved
	mineParam := scope.MineParam
	assigneeFilter := scope.AssigneeFilter
	scopeAll := scope.ScopeAll
	showScopeToggle := scope.ShowToggle
	projectFilter := h.sanitizeProjectQuery(c)

	memberMap := map[string][]model.WorkTaskMember{}
	if ids := taskIDsOf(placed); len(ids) > 0 {
		if m, err := h.repo.ListMembersByTaskIDs(ids); err == nil {
			memberMap = m
		}
	}
	if view == regViewDay {
		placed = filterTasksByParticipants(placed, memberMap, assigneeFilter)
	} else {
		placed = filterTasksByAssignee(placed, assigneeFilter)
	}
	placed = filterTasksByProject(placed, projectFilter)
	groupFilter := strings.TrimSpace(c.QueryParam("work_group_id"))
	placed = filterTasksByWorkGroup(placed, groupFilter)
	var asWorkUnconf map[string]bool
	placed, asWorkUnconf = h.prepareCalendarTasks(placed)
	baseCard := markASWorkTentative(placed, asWorkUnconf, h.taskCard)
	toCard := func(t model.WorkTask) model.WBCard {
		card := baseCard(t)
		if isAssignCardID(t.TaskID) { // 95-225: 배정 카드는 배정 범위 화면으로 연결하고 수정·이동은 막는다
			card.ActionHref = assignCardHref(strings.TrimPrefix(t.TaskID, assignCardPrefix))
			card.SourceHref = card.ActionHref
			card.NoEdit = true
		}
		if taskClosed(&t) && !canEditRegistrationTask(c, &t) {
			card.NoEdit = true // 95-191: 완료·취소 업무 「수정」은 관리자급만
		}
		return card
	}
	asCards, mntCards, adminCards, salesCards, unassignedCards, err := h.registerPalette(org, strings.TrimSpace(c.QueryParam("palette")) == "all")
	if err != nil {
		return err
	}
	workCards, err := h.paletteWorkCards(org)
	if err != nil {
		return err
	}
	asCards = filterCardsByAssignee(asCards, assigneeFilter)
	mntCards = filterCardsByAssignee(mntCards, assigneeFilter)
	adminCards = filterCardsByAssignee(adminCards, assigneeFilter)
	salesCards = filterCardsByAssignee(salesCards, assigneeFilter)
	workCards = filterCardsByAssignee(workCards, assigneeFilter)
	asCards = filterCardsByProject(asCards, projectFilter)
	mntCards = filterCardsByProject(mntCards, projectFilter)
	adminCards = filterCardsByProject(adminCards, projectFilter)
	salesCards = filterCardsByProject(salesCards, projectFilter)
	workCards = filterCardsByProject(workCards, projectFilter)
	unassignedCards = filterCardsByProject(unassignedCards, projectFilter)

	undatedTasks, err := h.repo.ListUndatedASTasksForOrg(org)
	if err != nil {
		return err
	}
	undatedTasks = filterTasksByAssignee(undatedTasks, assigneeFilter)
	undatedCards := undatedASCards(undatedTasks)
	if undatedWork, uErr := h.repo.ListUndatedASWorkTasksForOrg(org); uErr == nil {
		undatedWork = filterTasksByAssignee(undatedWork, assigneeFilter)
		undatedCards = append(undatedCards, undatedASWorkCards(undatedWork)...)
	}

	workProjects, _ := h.repo.ListWorkPickProjects(org)
	projects := workProjects
	assignees := listAssignableForPicker(h.userRepo, c)
	customers, _ := h.customerRepo.ListSelectable()
	var colorNames []string
	for _, u := range assignees {
		colorNames = append(colorNames, u.FullName)
	}
	for _, t := range placed {
		colorNames = append(colorNames, t.Assignee)
	}
	for _, c := range asCards {
		colorNames = append(colorNames, c.Assignee)
	}
	for _, c := range mntCards {
		colorNames = append(colorNames, c.Assignee)
	}
	for _, c := range adminCards {
		colorNames = append(colorNames, c.Assignee)
	}
	model.SetAssigneeColorOrder(colorNames)

	slotTimes := registerSlotTimes()
	dateStr := base.Format(dateLayout)
	var dayCols []RegisterDayColumn
	if view == regViewDay {
		var order []string
		for _, u := range assignees {
			order = append(order, u.FullName)
		}
		sort.Strings(order)
		dateCol := RegisterColumn{Date: dateStr, From: dateStr, To: dateStr}
		if len(period.Columns) > 0 {
			dateCol = period.Columns[0]
		}
		dayCols = buildRegisterAssigneeColumnsMembers(dateCol, placed, toCard, order, assigneeFilter, memberMap)
	} else {
		dayCols = buildRegisterDayColumns(period.Columns, placed, toCard)
	}
	holi := loadHolidays(h.mntRepo.Holidays(), period.From, period.To)
	var leaveItems []model.StaffLeave
	if h.mntRepo != nil {
		if lr := h.mntRepo.Leaves(); lr != nil {
			leaveItems, _ = lr.ListInRange(period.From, period.To)
		}
	}
	leaveMap := leaveBadgesByDate(leaveItems, currentUserID(c))
	decorateRegisterColumns(period.Columns, today, holi)
	attachColumnLeaves(period.Columns, leaveMap)
	decorateRegisterDayColumns(dayCols, today, holi)
	h.stampRegisterPartialDays(dayCols)
	var dayLeaveNames []string
	leaveHit := map[string]bool{}
	for _, b := range leaveMap[dateStr] {
		if b.Name != "" && !leaveHit[b.Name] {
			leaveHit[b.Name] = true
			dayLeaveNames = append(dayLeaveNames, b.Name)
		}
	}
	regNames := map[string]bool{}
	for _, u := range assignees {
		regNames[strings.TrimSpace(u.FullName)] = true
	}
	if view == regViewDay {
		for i := range dayCols {
			n := strings.TrimSpace(dayCols[i].Assignee)
			if leaveHit[n] {
				dayCols[i].OnLeave = true
			}
			if n != "" && !dayCols[i].Unassigned && !regNames[n] {
				dayCols[i].Unregistered = true
			}
		}
	} else {
		for i := range dayCols {
			if dayCols[i].HolidayName == "" {
				dayCols[i].Leaves = groupLeaveBadges(leaveMap[dayCols[i].Date])
			}
		}
	}
	// 드롭 존용 빈 행(카드는 DayColumns.Blocks에 절대 배치)
	rows := h.buildRegisterRows(period.Columns, nil)
	assigneeLegend := h.dropForeignLegend(buildAssigneeLegend(placed, assignees, asCards, mntCards, adminCards, salesCards, unassignedCards))
	gridHeightStyle, slotTopStyles := registerGridStyles(len(slotTimes))
	var monthWeeks [][]RegisterMonthDay
	if view == regViewMonth {
		monthWeeks = buildRegisterMonthWeeks(base, today, placed, toCard)
		decorateMonthWeeks(monthWeeks, today, holi, leaveMap)
	}

	filterAssignee := assigneeFilter
	mineForQuery := ""
	if showScopeToggle {
		if mineParam == "0" {
			mineForQuery = "0"
			filterAssignee = ""
		} else {
			filterAssignee = ""
		}
	}
	display := strings.TrimSpace(c.QueryParam("display"))
	if view != regViewDay || display != "kanban" {
		display = "timetable"
	}

	var kanbanCols []RegisterKanbanColumn
	kanbanTotal := 0
	if display == "kanban" {
		cols, total, kErr := h.loadRegisterKanban(dateStr, assigneeFilter, org)
		if kErr != nil {
			return kErr
		}
		h.stampKanbanRegistrationAccess(c, cols)
		kanbanCols, kanbanTotal = cols, total
	}

	filterQ := registerFilterQueryDisplay(filterAssignee, projectFilter, mineForQuery, "")
	displayQ := registerFilterQueryDisplay(filterAssignee, projectFilter, mineForQuery, display)
	regBase := registerURLDisplay(view, dateStr, filterAssignee, projectFilter, mineForQuery, display)

	writeBase := canWriteWorkboard(c)
	dayPast := registerPastDayLockEnabled && view == regViewDay && dateStr < today
	unlocked, unlockExp := h.registerDayUnlocked(c, dateStr)
	canWrite := writeBase && (!dayPast || unlocked)
	canUnlock := registerPastDayLockEnabled && writeBase && isAdminRole(c) && dayPast && !unlocked
	unlockExpLabel := ""
	if !unlockExp.IsZero() {
		unlockExpLabel = unlockExp.Format("15:04")
	}
	wgItems, wgJSON := h.workGroupPicks(c)

	data := map[string]interface{}{
		"Title":                "일일 업무 등록",
		"Active":               NavWorkRegister,
		"View":                 view,
		"ViewLabel":            registerViewLabel(view),
		"Display":              display,
		"DisplayQ":             displayQ,
		"KanbanColumns":        kanbanCols,
		"KanbanTotal":          kanbanTotal,
		"KanbanDrag":           canWrite,
		"KanbanDrop":           "el",
		"KanbanHint":           "유형 열 합계는 머리글 건수의 합과 같습니다. 한 카드는 한 열에만 있습니다.",
		"Date":                 dateStr,
		"PeriodLabel":          period.Label,
		"PrevDate":             period.Prev,
		"NextDate":             period.Next,
		"Today":                today,
		"Columns":              period.Columns,
		"DayColumns":           dayCols,
		"MonthWeeks":           monthWeeks,
		"SlotTimes":            slotTimes,
		"SlotRem":              registerSlotRem,
		"GridHeightStyle":      gridHeightStyle,
		"SlotTopStyles":        slotTopStyles,
		"Rows":                 rows,
		"AssigneeLegend":       assigneeLegend,
		"ASCards":              asCards,
		"MntCards":             mntCards,
		"AdminCards":           adminCards,
		"SalesCards":           salesCards,
		"WorkCards":            workCards,
		"UnassignedCards":      unassignedCards,
		"PaletteAll":           strings.TrimSpace(c.QueryParam("palette")) == "all",
		"UndatedCards":         undatedCards,
		"PlacedCount":          len(placed),
		"Projects":             projects,
		"WorkProjects":         workProjects,
		"Assignees":            assignees,
		"AssigneeRequired":     requiresAssigneeChoice(c),
		"Customers":            customers,
		"AssigneeFilter":       assigneeFilter,
		"ProjectFilter":        projectFilter,
		"AssigneeQ":            filterQ, // 하위호환: 템플릿 링크용 (&assignee=&project=)
		"FilterQ":              filterQ,
		"Role":                 role,
		"RoleUnresolved":       roleUnresolved,
		"ShowScopeToggle":      showScopeToggle,
		"ScopeAll":             scopeAll,
		"MineParam":            mineParam,
		"TeamHref":             registerURLDisplay(view, dateStr, "", projectFilter, "0", display),
		"MineHref":             registerURLDisplay(view, dateStr, "", projectFilter, "", display),
		"ScopeNote":            registerScopeNote(role, scopeAll, assigneeFilter, roleUnresolved),
		"ExtraAssignees":       extraAssigneesForDay(view, assigneeFilter, assignees, dayCols),
		"DayLeaveNames":        dayLeaveNames,
		"AssigneeColMin":       registerAssigneeColMinPx,
		"ModalRedirect":        regBase,
		"CanWrite":             canWrite,
		"PastDayLocked":        dayPast && !unlocked,
		"CanUnlockPast":        canUnlock,
		"EditUnlocked":         unlocked && dayPast,
		"UnlockExpires":        unlockExpLabel,
		"UnlockRedirect":       regBase,
		"FlashOK":              c.QueryParam("ok"),
		"FlashErr":             c.QueryParam("err"),
		"AssigneePickDisabled": assigneePickDisabled(c),
		"WorkGroups":           wgItems,
		"WorkGroupsJSON":       wgJSON,
		"WorkGroupFilter":      groupFilter,
	}
	attachWorkSubmitToken(data)
	attachNewWorkAssigneePicker(c, h.userRepo, data)
	attachProjectFilter(c, h, data, "reg-project")
	attachProjectPicker(c, h, data, ProjectPickerOpts{AllowPending: true})
	data["ProjectPickerWork"] = buildProjectPicker(c, h, ProjectPickerOpts{})
	data["ProjectPickerClosed"] = buildProjectPicker(c, h, ProjectPickerOpts{IncludeClosed: true, AllowPending: true})
	data["HeldAssignments"] = h.heldAssignmentsFor(c) // 95-225 보류 그룹 카드
	data["DeferredGroups"] = h.deferredGroupsFor(c)   // 95-226 대기 업무 그룹
	return c.Render(http.StatusOK, "workboard/register.html", data)
}

const (
	hintASLookupMinQ = "두 글자 이상 입력하세요"
	msgASLookupNone  = "AS가 존재하지 않습니다."
	msgASLookupPlace = "이미 일일업무로 등록된 AS입니다"
)

type asRegisterLookupItem struct {
	ASID     string `json:"as_id"`
	Number   string `json:"as_number"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Kind     string `json:"kind"`
	Placed   bool   `json:"placed"`
	TaskID   string `json:"task_id,omitempty"`
	TaskHref string `json:"task_href,omitempty"`
	Assignee string `json:"assignee,omitempty"`
	When     string `json:"when,omitempty"`
	ASHref   string `json:"as_href"`
}

func asRegisterClosed(status string) bool {
	switch strings.TrimSpace(status) {
	case "completed", "closed", "cancelled", "admin_work":
		return true
	default:
		return false
	}
}

func formatASLookupWhen(t model.WorkTask) string {
	d := strings.TrimSpace(t.WorkDate)
	st, en := strings.TrimSpace(t.StartTime), strings.TrimSpace(t.EndTime)
	if st != "" && en != "" {
		return d + " " + st + "–" + en
	}
	if st != "" {
		return d + " " + st
	}
	return d
}

// LookupRegisterAS 일일업무 등록 AS 검색의 이유 안내. 95-7
func (h *WorkboardHandler) LookupRegisterAS(c echo.Context) error {
	q := strings.TrimSpace(c.QueryParam("q"))
	org := currentOrg(c)
	canCreate := canReceiveAS(c)
	resp := map[string]any{
		"kind":       "missing",
		"hint":       "",
		"can_create": canCreate,
		"new_href":   "/as/new",
		"items":      []asRegisterLookupItem{},
	}
	if len([]rune(q)) < 2 {
		resp["kind"] = "short"
		resp["hint"] = hintASLookupMinQ
		return c.JSON(http.StatusOK, resp)
	}
	if org == "" {
		resp["kind"] = "missing"
		resp["hint"] = msgASLookupNone
		return c.JSON(http.StatusOK, resp)
	}
	hits, err := h.asRepo.LookupForRegister(org, q, 20)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(hits))
	for _, h0 := range hits {
		ids = append(ids, h0.ASID)
	}
	placed, err := h.repo.LatestPlacedASTasks(ids)
	if err != nil {
		return err
	}
	var items []asRegisterLookupItem
	openN, placedN, closedN := 0, 0, 0
	for _, hit := range hits {
		it := asRegisterLookupItem{
			ASID:   hit.ASID,
			Number: hit.ASNumber,
			Name:   hit.OrgName,
			Status: hit.Status,
			ASHref: asOpenHref(hit.ASID),
		}
		if t, ok := placed[hit.ASID]; ok {
			it.Placed = true
			it.Kind = "placed"
			it.TaskID = t.TaskID
			it.TaskHref = "/workboard/tasks/" + t.TaskID
			it.Assignee = t.Assignee
			if it.Assignee == "" {
				it.Assignee = hit.AssignedTo
			}
			it.When = formatASLookupWhen(t)
			placedN++
		} else if asRegisterClosed(hit.Status) {
			it.Kind = "closed"
			closedN++
		} else {
			it.Kind = "open"
			openN++
		}
		items = append(items, it)
	}
	if openN > 0 {
		resp["kind"] = "ok"
		resp["items"] = items
		return c.JSON(http.StatusOK, resp)
	}
	if placedN > 0 {
		resp["kind"] = "placed"
		resp["hint"] = msgASLookupPlace
		resp["items"] = items
		return c.JSON(http.StatusOK, resp)
	}
	if closedN > 0 {
		resp["kind"] = "closed"
		resp["hint"] = "완료된 AS입니다"
		resp["items"] = items
		return c.JSON(http.StatusOK, resp)
	}
	resp["kind"] = "missing"
	resp["hint"] = msgASLookupNone
	if h.customerRepo != nil {
		ids, err := h.customerRepo.ExactCustomerIDsByOrgName(org, q)
		if err != nil {
			return err
		}
		if len(ids) == 1 {
			resp["new_href"] = "/as/new?customer_id=" + url.QueryEscape(ids[0])
		}
	}
	return c.JSON(http.StatusOK, resp)
}

// normalizeAssigneeFilter 빈 값·all·팀전체 → 팀전체(필터 없음).
func normalizeAssigneeFilter(raw string) string {
	s := strings.TrimSpace(raw)
	switch s {
	case "", "all", "팀전체":
		return ""
	default:
		return s
	}
}

func assigneeQuerySuffix(assignee string) string {
	return registerFilterQuery(assignee, "")
}

func registerFilterQuery(assignee, project string) string {
	return registerFilterQueryMine(assignee, project, "")
}

func registerFilterQueryMine(assignee, project, mine string) string {
	return registerFilterQueryDisplay(assignee, project, mine, "")
}

func registerFilterQueryDisplay(assignee, project, mine, display string) string {
	v := url.Values{}
	if assignee != "" {
		v.Set("assignee", assignee)
	}
	if project != "" {
		v.Set("project", project)
	}
	if mine != "" {
		v.Set("mine", mine)
	}
	if display == "kanban" {
		v.Set("display", "kanban")
	}
	enc := v.Encode()
	if enc == "" {
		return ""
	}
	return "&" + enc
}

func registerURL(view, date, assignee string) string {
	return registerURLWithProject(view, date, assignee, "")
}

func registerURLWithProject(view, date, assignee, project string) string {
	return registerURLFull(view, date, assignee, project, "")
}

func registerURLFull(view, date, assignee, project, mine string) string {
	return registerURLDisplay(view, date, assignee, project, mine, "")
}

func registerURLDisplay(view, date, assignee, project, mine, display string) string {
	if view != regViewDay {
		display = ""
	}
	return fmt.Sprintf("/workboard/register?view=%s&date=%s%s", view, date, registerFilterQueryDisplay(assignee, project, mine, display))
}

func registerScopeNote(role string, scopeAll bool, assignee string, unresolved bool) string {
	if unresolved {
		return "역할을 확인하지 못해 팀 전체로 표시합니다"
	}
	if assignee != "" && (model.IsAdminGrade(role) || role == model.RoleSupport) {
		return assignee + " 배정 업무"
	}
	if (role == model.RoleTech || role == model.RoleSales) && !scopeAll {
		return "내 배정 업무"
	}
	return "팀 전체"
}

func filterTasksByAssignee(tasks []model.WorkTask, assignee string) []model.WorkTask {
	if assignee == "" {
		return tasks
	}
	var out []model.WorkTask
	for _, t := range tasks {
		if strings.TrimSpace(t.Assignee) == assignee {
			out = append(out, t)
		}
	}
	return out
}

func undatedASCards(tasks []model.WorkTask) []model.WBCard {
	out := make([]model.WBCard, 0, len(tasks))
	for _, t := range tasks {
		dur := t.DurationMin
		if dur <= 0 {
			dur = 30
		}
		out = append(out, model.WBCard{
			Kind:         "task",
			RefID:        t.TaskID,
			Category:     model.WBSourceAS,
			Title:        t.Title,
			SubTitle:     t.Description,
			SourceNumber: t.SourceID,
			SourceHref:   asOpenHref(t.SourceID),
			SourceRole:   t.SourceRole,
			Assignee:     t.Assignee,
			DurationMin:  dur,
			TaskID:       t.TaskID,
		})
	}
	return out
}

func applyBoardPeopleFilter(tasks []model.WorkTask, members map[string][]model.WorkTaskMember, scope boardScope) []model.WorkTask {
	if scope.MembersRequested {
		return filterTasksByMemberIDs(tasks, members, scope.MemberIDs, scope.memberNames())
	}
	return filterTasksByParticipants(tasks, members, scope.AssigneeFilter)
}

func filterTasksByMemberIDs(tasks []model.WorkTask, members map[string][]model.WorkTaskMember, ids, names []string) []model.WorkTask {
	idSet := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			idSet[id] = true
		}
	}
	nameSet := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n != "" {
			nameSet[n] = true
		}
	}
	if len(idSet) == 0 && len(nameSet) == 0 {
		return nil
	}
	var out []model.WorkTask
	for _, t := range tasks {
		if idSet[strings.TrimSpace(t.AssigneeUserID)] {
			out = append(out, t)
			continue
		}
		hit := false
		for _, m := range members[t.TaskID] {
			if idSet[strings.TrimSpace(m.UserID)] {
				hit = true
				break
			}
			if strings.TrimSpace(m.UserID) == "" && nameSet[strings.TrimSpace(m.Assignee)] {
				hit = true
				break
			}
		}
		if hit {
			out = append(out, t)
			continue
		}
		if strings.TrimSpace(t.AssigneeUserID) == "" && nameSet[strings.TrimSpace(t.Assignee)] {
			out = append(out, t)
		}
	}
	return out
}

func filterCardsByMemberNames(cards []model.WBCard, names []string) []model.WBCard {
	nameSet := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n != "" {
			nameSet[n] = true
		}
	}
	if len(nameSet) == 0 {
		return nil
	}
	var out []model.WBCard
	for _, c := range cards {
		if nameSet[strings.TrimSpace(c.Assignee)] {
			out = append(out, c)
		}
	}
	return out
}

func filterTasksByParticipants(tasks []model.WorkTask, members map[string][]model.WorkTaskMember, assignee string) []model.WorkTask {
	assignee = strings.TrimSpace(assignee)
	if assignee == "" {
		return tasks
	}
	var out []model.WorkTask
	for _, t := range tasks {
		if strings.TrimSpace(t.Assignee) == assignee {
			out = append(out, t)
			continue
		}
		for _, m := range members[t.TaskID] {
			if strings.TrimSpace(m.Assignee) == assignee {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

func filterTasksByProject(tasks []model.WorkTask, projectID string) []model.WorkTask {
	if projectID == "" {
		return tasks
	}
	var out []model.WorkTask
	for _, t := range tasks {
		if strings.TrimSpace(t.ProjectID) == projectID {
			out = append(out, t)
		}
	}
	return out
}

func filterCardsByProject(cards []model.WBCard, projectID string) []model.WBCard {
	if projectID == "" {
		return cards
	}
	var out []model.WBCard
	for _, c := range cards {
		if strings.TrimSpace(c.ProjectID) == projectID {
			out = append(out, c)
		}
	}
	return out
}

func filterCardsByAssignee(cards []model.WBCard, assignee string) []model.WBCard {
	if assignee == "" {
		return cards
	}
	var out []model.WBCard
	for _, c := range cards {
		if strings.TrimSpace(c.Assignee) == assignee {
			out = append(out, c)
		}
	}
	return out
}

func registerViewLabel(view string) string {
	switch view {
	case regViewWeek:
		return "주간 업무 등록"
	case regViewMonth:
		return "월간 업무 등록"
	default:
		return "일일 업무 등록"
	}
}

type registerPeriod struct {
	Columns    []RegisterColumn
	From, To   string
	Prev, Next string
	Label      string
}

var weekdayKR = [...]string{"일", "월", "화", "수", "목", "금", "토"}

func buildRegisterPeriod(view string, base time.Time, today string) registerPeriod {
	switch view {
	case regViewWeek:
		mon := base.AddDate(0, 0, -mondayOffset(base))
		p := registerPeriod{
			From:  mon.Format(dateLayout),
			To:    mon.AddDate(0, 0, 6).Format(dateLayout),
			Prev:  mon.AddDate(0, 0, -7).Format(dateLayout),
			Next:  mon.AddDate(0, 0, 7).Format(dateLayout),
			Label: fmt.Sprintf("%s ~ %s", mon.Format("2006.01.02"), mon.AddDate(0, 0, 6).Format("01.02")),
		}
		for i := 0; i < 7; i++ {
			d := mon.AddDate(0, 0, i)
			ds := d.Format(dateLayout)
			p.Columns = append(p.Columns, RegisterColumn{
				Label:   weekdayKR[int(d.Weekday())],
				Sub:     d.Format("1/2"),
				Date:    ds,
				From:    ds,
				To:      ds,
				IsToday: ds == today,
			})
		}
		return p

	case regViewMonth:
		first := time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location())
		last := first.AddDate(0, 1, -1)
		// 월간은 캘린더 그리드로 렌더(Columns는 비움 — MonthWeeks 사용)
		return registerPeriod{
			From:  first.Format(dateLayout),
			To:    last.Format(dateLayout),
			Prev:  first.AddDate(0, -1, 0).Format(dateLayout),
			Next:  first.AddDate(0, 1, 0).Format(dateLayout),
			Label: first.Format("2006년 01월"),
		}

	default:
		ds := base.Format(dateLayout)
		return registerPeriod{
			From: ds, To: ds,
			Prev:  base.AddDate(0, 0, -1).Format(dateLayout),
			Next:  base.AddDate(0, 0, 1).Format(dateLayout),
			Label: fmt.Sprintf("%s (%s)", base.Format("2006.01.02"), weekdayKR[int(base.Weekday())]),
			Columns: []RegisterColumn{{
				Label:   weekdayKR[int(base.Weekday())] + "요일",
				Sub:     base.Format("1/2"),
				Date:    ds,
				From:    ds,
				To:      ds,
				IsToday: ds == today,
			}},
		}
	}
}

// mondayOffset 월요일을 주의 시작으로 보고 그 주의 시작까지 며칠 전인지 반환한다.
func mondayOffset(t time.Time) int {
	return (int(t.Weekday()) + 6) % 7
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (h *WorkboardHandler) buildRegisterRows(cols []RegisterColumn, placed []model.WorkTask) []RegisterRow {
	return buildRegisterRowsWith(cols, placed, h.taskCard)
}

func buildRegisterRows(cols []RegisterColumn, placed []model.WorkTask) []RegisterRow {
	return buildRegisterRowsWith(cols, placed, taskCardFromWork)
}

func buildRegisterRowsWith(cols []RegisterColumn, placed []model.WorkTask, toCard func(model.WorkTask) model.WBCard) []RegisterRow {
	rows := make([]RegisterRow, 0, ((workdayEndHour-workdayStartHour)*60)/15+1)
	for hour := workdayStartHour; hour <= workdayEndHour; hour++ {
		for m := 0; m < 60; m += 15 {
			if hour == workdayEndHour && m > 0 {
				break
			}
			hhmm := fmt.Sprintf("%02d:%02d", hour, m)
			row := RegisterRow{Time: hhmm, IsHour: m == 0}
			for i, col := range cols {
				cell := RegisterCell{Column: i, Date: col.Date, Time: hhmm, IsToday: col.IsToday}
				for _, t := range placed {
					if t.StartTime != hhmm || t.WorkDate < col.From || t.WorkDate > col.To {
						continue
					}
					cell.Cards = append(cell.Cards, toCard(t))
				}
				row.Cells = append(row.Cells, cell)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func (h *WorkboardHandler) taskCard(t model.WorkTask) model.WBCard {
	card := taskCardFromWork(t)
	// 95-215 규칙 O: 미완료 카드의 담당이 그 업무 조직 소속이 아니면 이름을 감춘다(카드는 남기고 미배정 쪽에 보인다).
	// 모든 카드 경로(일정표·칸반·팔레트)가 이 함수를 거치므로 한 곳에서 처리한다. 저장값은 바꾸지 않는다.
	if h != nil && h.userRepo != nil && !taskClosed(&t) &&
		h.userRepo.NeedsReassign(t.OrgID, t.Assignee, false) {
		card.Assignee = ""
		card.AssigneeReassign = true
	}
	switch t.SourceType {
	case model.WBSourceAS:
		card.SourceNumber = t.SourceID
		card.SourceHref = asOpenHref(t.SourceID)
		card.ActionHref = asOpenHref(t.SourceID)
	case model.WBSourceASWork:
		card.SourceNumber = t.SourceID
		card.SourceHref = "/as/work/" + t.SourceID + "/action"
		card.ActionHref = card.SourceHref
	case model.WBSourceMaintenance:
		if h.mntRepo != nil {
			if v, _ := h.mntRepo.GetVisit(t.SourceID); v != nil {
				card.SourceNumber = mntVisitNumber(*v)
				card.SourceHref = mntVisitHref(*v)
				card.ActionHref = mntVisitActionHref(*v)
				card.ProductType = v.ProductType
			}
		}
		if card.ProductType == "" {
			card.ProductType = productFromMaintDesc(t.Description)
		}
	case model.WBSourceSalesActivity:
		if sid := h.repo.SalesIDByActivity(t.SourceID); sid != "" {
			card.SourceHref = "/sales/" + sid
			card.ActionHref = "/sales/" + sid
			card.SourceNumber = t.SourceID
		}
	}
	return card
}

// registerSyncWindow 일정표 기간에 대기열 점검(−7/+45일)을 덮는 동기화 구간.
func registerSyncWindow(from, to string) (string, string) {
	f, err1 := time.ParseInLocation(dateLayout, strings.TrimSpace(from), time.Local)
	t, err2 := time.ParseInLocation(dateLayout, strings.TrimSpace(to), time.Local)
	if err1 != nil || err2 != nil {
		return from, to
	}
	return f.AddDate(0, 0, -14).Format(dateLayout), t.AddDate(0, 0, 45).Format(dateLayout)
}

// syncMaintenanceTasks 정기점검 일정(방문)을 기준으로 일일업무의 상태·일자·담당자를 맞춘다.
// 점검 일정 화면에서 날짜를 바꿔도 일일 업무 등록에 그대로 보이도록 화면 진입 때마다 보정한다.
func (h *WorkboardHandler) syncMaintenanceTasks(from, to, orgID string) {
	if h == nil || h.repo == nil {
		return
	}
	h.repo.SyncMaintenanceBoardRangeForOrg(from, to, orgID)
}

// syncVisitDateFromTask 일정표에서 카드를 다른 날짜로 옮기면 원본 일정도 함께 옮긴다.
func (h *WorkboardHandler) syncVisitDateFromTask(sourceType, sourceID, workDate string) {
	if strings.TrimSpace(sourceID) == "" || strings.TrimSpace(workDate) == "" {
		return
	}
	switch sourceType {
	case model.WBSourceMaintenance:
		if h.mntRepo != nil {
			_ = h.mntRepo.SetVisitDate(sourceID, workDate)
		}
	case model.WBSourceAS:
		if h.asRepo != nil {
			_ = h.asRepo.UpdateVisitScheduledDate(sourceID, workDate, true)
		}
	case model.WBSourceASWork:
		if h.asH != nil && h.asH.workRepo != nil {
			_ = h.asH.workRepo.SetScheduledDate(sourceID, workDate)
		}
	}
}

// registerPalette 아직 일정표에 올리지 않은 AS·정기점검·행정·영업·미배정 카드
func (h *WorkboardHandler) registerPalette(orgID string, showAll bool) (as, mnt, admin, sales, unassigned []model.WBCard, err error) {
	if strings.TrimSpace(orgID) == "" {
		orgID = repository.OrgAll
	}
	usedSource, err := h.repo.PlacedSourceKeys()
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}

	if h.asRepo != nil {
		status := "open"
		if showAll {
			status = ""
		}
		items, _, e := h.asRepo.ListFiltered(orgID, status, "", "", nil, "", "", 1, 400)
		if e != nil {
			return nil, nil, nil, nil, nil, e
		}
		var open []model.ASListItem
		for _, it := range items {
			if usedSource[model.WBSourceAS+":"+it.ASID] && !showAll {
				continue
			}
			open = append(open, it)
		}
		titles := buildASTitleMap(open)
		for _, it := range open {
			closed := it.Status == "completed" || it.Status == "closed" || it.Status == "cancelled"
			card := model.WBCard{
				Kind:         model.WBSourceAS,
				RefID:        it.ASID,
				Category:     model.WBSourceAS,
				Title:        titles[it.ASID],
				SubTitle:     it.Symptom,
				SourceNumber: it.ASNumber,
				SourceHref:   asOpenHref(it.ASID),
				Assignee:     it.AssignedTo,
				PlannedDay:   it.VisitScheduledDate,
				DurationMin:  30,
				Unassigned:   strings.TrimSpace(it.AssignedTo) == "",
				Dimmed:       closed,
				Status:       it.Status,
			}
			// 95-282: AS 미배정 카드는 CollectUnassigned 한 곳에서만 만든다(이 경로는 담당자 있는 카드만).
			// palette=all 이어도 완료·종료·취소 건이 담당자 없이 미배정 카드로 남지 않는다.
			if card.Unassigned {
				continue
			}
			as = append(as, card)
		}
	}

	if h.mntRepo != nil {
		visits, e := h.mntVisitsForPalette(orgID)
		if e != nil {
			return nil, nil, nil, nil, nil, e
		}
		for _, v := range visits {
			if usedSource[model.WBSourceMaintenance+":"+v.VisitID] && !showAll {
				continue
			}
			if v.Completed && !showAll {
				continue
			}
			name := v.ShortName
			if name == "" {
				name = v.OrgName
			}
			num := mntVisitNumber(v)
			mnt = append(mnt, model.WBCard{
				Kind:         model.WBSourceMaintenance,
				RefID:        v.VisitID,
				Category:     model.WBSourceMaintenance,
				Title:        model.FormatMaintenanceWorkTitle(name, num),
				SubTitle:     model.FormatMaintenanceDescription(v.ProductType, name),
				ProductType:  v.ProductType,
				SourceNumber: num,
				SourceHref:   "/maintenance/visits/" + v.VisitID,
				Assignee:     v.Assignee,
				PlannedDay:   v.VisitDate,
				DurationMin:  30,
				Unassigned:   strings.TrimSpace(v.Assignee) == "",
				Dimmed:       v.Completed,
			})
		}
	}

	adminTasks, err := h.repo.ListUnplacedTasks(orgID, []string{model.WBWorkAdmin, model.WBWorkSupport})
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	salesTasks, err := h.repo.ListUnplacedTasks(orgID, []string{model.WBWorkSales})
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for _, t := range adminTasks {
		admin = append(admin, paletteTaskCard(t, false))
	}
	for _, t := range salesTasks {
		sales = append(sales, paletteTaskCard(t, false))
	}

	if h.workBoard != nil {
		items, e := h.workBoard.CollectUnassigned(orgID)
		if e != nil {
			return nil, nil, nil, nil, nil, e
		}
		seen := map[string]bool{}
		for _, it := range items {
			kind := paletteKindFromPrefix(it.Prefix, it.Href)
			// 95-282: (kind, ref_id) 중복 제거 + 이미 일정에 올린 원본(usedSource)은 제외 — AS·정기점검·작업 모두 같은 규칙.
			dupKey := kind + ":" + it.RefID
			if seen[dupKey] {
				continue
			}
			seen[dupKey] = true
			if !showAll && usedSource[paletteSourceKey(kind)+":"+it.RefID] {
				continue
			}
			unassigned = append(unassigned, model.WBCard{
				Kind:         kind,
				RefID:        it.RefID,
				Category:     model.WBCategory(it.Prefix),
				Title:        it.Title,
				SubTitle:     it.OrgName,
				SourceNumber: it.RefNumber,
				SourceHref:   it.Href,
				Assignee:     it.Assignee,
				PlannedDay:   it.ScheduledDate,
				DurationMin:  30,
				Unassigned:   true,
			})
		}
	}
	return as, mnt, admin, sales, unassigned, nil
}

// paletteSourceKey 팔레트 카드 종류 → work_tasks.source_type(이미 일정에 올렸는지 usedSource 와 맞출 때).
func paletteSourceKey(kind string) string {
	switch kind {
	case "wi":
		return model.WBSourceASWork
	case "task":
		return "task"
	default:
		return kind
	}
}

func paletteTaskCard(t model.WorkTask, dimmed bool) model.WBCard {
	planned := t.DueDate
	if t.WorkDate != "" {
		planned = t.WorkDate
	}
	title := t.Title
	if t.ParentTaskID != "" {
		title = "└ " + title
	}
	cat := model.WBWorkAdmin
	if t.WorkType == model.WBWorkSupport {
		cat = model.WBWorkSupport
	}
	if t.WorkType == model.WBWorkSales || t.SourceType == model.WBSourceSalesActivity {
		cat = model.WBSourceSalesActivity
	}
	if t.WorkType == model.WBWorkProjectWork {
		cat = model.WBWorkProjectWork
		title = model.FormatProjectWorkTitle(t.Title)
	}
	if t.ProjectMatchPending {
		title = title + " · 사업명 매칭 필요"
	}
	sub := t.Description
	if t.WorkType == model.WBWorkProjectWork {
		sub = projectWorkSub(t)
	}
	card := model.WBCard{
		Kind:         "task",
		RefID:        t.TaskID,
		TaskID:       t.TaskID,
		Category:     cat,
		Title:        title,
		SubTitle:     sub,
		SourceNumber: t.TaskID,
		SourceHref:   "/workboard/tasks/" + t.TaskID,
		Assignee:     t.Assignee,
		PlannedDay:   planned,
		DurationMin:  t.DurationMin,
		ParentTaskID: t.ParentTaskID,
		Unassigned:   strings.TrimSpace(t.Assignee) == "",
		Dimmed:       dimmed || t.Status == model.WBTaskComplete,
		Status:       t.Status,
	}
	if t.WorkType == model.WBWorkProjectWork && t.TaskID != "" {
		card.ActionHref = projectWorkActionPath(t.TaskID)
	}
	return card
}

func paletteKindFromPrefix(prefix, href string) string {
	switch prefix {
	case model.WorkPrefixAS:
		if strings.Contains(href, "/as/work/") {
			return "wi"
		}
		return model.WBSourceAS
	case model.WorkPrefixConfirm, model.WorkPrefixSupport:
		return "wi"
	case model.WorkPrefixMaintenance:
		return model.WBSourceMaintenance
	case model.WorkPrefixSales:
		return "task"
	default:
		return "task"
	}
}

// Schedule 카드를 일정표의 날짜·시각에 배치한다. AS·정기점검 카드는 업무로 복사해 원본과 연결한다.
func (h *WorkboardHandler) Schedule(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	kind := strings.TrimSpace(c.FormValue("kind"))
	refID := strings.TrimSpace(c.FormValue("ref_id"))
	date := strings.TrimSpace(c.FormValue("work_date"))
	start := strings.TrimSpace(c.FormValue("start_time"))
	if refID == "" || date == "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=place"))
	}
	if !h.canEditRegisterDate(c, date) {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=past"))
	}
	durFallback := 30
	if d := strings.TrimSpace(c.FormValue("duration_min")); d != "" {
		fmtScanInt(d, &durFallback)
	}
	sel, selErr := h.taskSelectionFromForm(c, false)
	if selErr != nil {
		return rejectPickerErr(c, selErr, redirectBack(c, ""))
	}
	assignee := strings.TrimSpace(sel.PrimaryName)
	if assignee == "" {
		assignee = strings.TrimSpace(c.FormValue("assignee"))
	}
	assigneeUID := strings.TrimSpace(sel.PrimaryUserID)
	pickedExplicit := assignee != ""
	excludeID := ""
	if kind == "task" {
		excludeID = refID
		if existing, _ := h.repo.GetTask(refID); existing != nil {
			if err := rejectScheduleIfClosed(c, existing); err != nil {
				return err
			}
			if assigneeFilled(existing.Assignee, existing.AssigneeUserID, existing.WorkGroupID) {
				if err := denyUnlessCanEditTask(c, existing); err != nil {
					return err
				}
			}
			if assignee == "" {
				assignee = strings.TrimSpace(existing.Assignee)
				if assigneeUID == "" {
					assigneeUID = strings.TrimSpace(existing.AssigneeUserID)
				}
			}
		}
	} else if kind == model.WBSourceAS || kind == model.WBSourceMaintenance {
		if existing, _ := h.repo.GetTaskBySource(kind, refID); existing != nil {
			if err := rejectScheduleIfClosed(c, existing); err != nil {
				return err
			}
			if assigneeFilled(existing.Assignee, existing.AssigneeUserID, existing.WorkGroupID) {
				if err := denyUnlessCanEditTask(c, existing); err != nil {
					return err
				}
			}
			excludeID = existing.TaskID
			if assignee == "" {
				assignee = strings.TrimSpace(existing.Assignee)
				if assigneeUID == "" {
					assigneeUID = strings.TrimSpace(existing.AssigneeUserID)
				}
			}
		} else if assignee == "" {
			assignee = h.sourceAssignee(kind, refID)
		}
	}
	if strings.TrimSpace(assignee) == "" {
		if requiresAssigneeChoice(c) {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, focusAssigneeQuery))
		}
		assignee = pickerPersonLabel(currentUserDisplayName(c))
		assigneeUID = currentUserID(c)
		if assignee == "" {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, focusAssigneeQuery))
		}
	}
	prevAssignee, org := "", assignableOrgID(c)
	if kind == "task" {
		if existing, _ := h.repo.GetTask(refID); existing != nil {
			if err := denyOtherOrgTask(c, existing); err != nil {
				return err
			}
			prevAssignee = existing.Assignee
			org = taskOrgID(c, existing)
		}
	} else if kind == model.WBSourceAS || kind == model.WBSourceMaintenance {
		prevAssignee = h.sourceAssignee(kind, refID)
	}
	if pickedExplicit && strings.TrimSpace(prevAssignee) != strings.TrimSpace(assignee) &&
		currentRole(c) == model.RoleOrgAdmin &&
		isSelfAssign(currentUserID(c), currentUserDisplayName(c), ctxString(c, "username"), assigneeUID, assignee, "") {
		return echo.NewHTTPError(http.StatusBadRequest, "조직관리자 본인에게는 배정할 수 없습니다")
	}
	if err := checkAssigneeInOrg(h.userRepo, org, assignee, "", prevAssignee); err != nil {
		return err
	}
	// 시작시각이 비면 같은 담당자 기준으로 빈 자리에 올린다(일·주 동일).
	if start == "" {
		s, e, err := h.repo.NextFreeSlotForAssignee(date, assignee, durFallback, excludeID)
		if err != nil {
			return err
		}
		if s == "" {
			return overlapDone(overlapRedirect(c, assigneeOverlapMessage(assignee, "07:00", "20:00")))
		}
		start = s
		_ = e
	}
	end, dur := parseDurationForm(start, c.FormValue("end_time"), c.FormValue("duration_min"), durFallback)
	occ := []string{assignee}
	if strings.TrimSpace(c.FormValue("assignee_multi")) == "1" {
		var supports []model.WorkTaskMember
		for _, p := range sel.People {
			if p.Role == model.WBMemberSupport {
				supports = append(supports, model.WorkTaskMember{
					Assignee: p.Name, UserID: p.UserID, Role: p.Role, DurationMin: p.DurationMin,
				})
			}
		}
		occ = occupancyNames(assignee, supports)
	} else if excludeID != "" {
		if ms, err := h.repo.ListMembers(excludeID); err == nil {
			var supports []model.WorkTaskMember
			for _, m := range ms {
				if m.IsSupport() {
					supports = append(supports, m)
				}
			}
			occ = occupancyNames(assignee, supports)
		}
	}
	if err := h.rejectIfOverlap(c, date, start, end, excludeID, occ); err != nil {
		return overlapDone(err)
	}

	var openedTaskID string
	createdNew := false
	switch kind {
	case "task":
		var carryOld *model.WorkTask
		var carryDue string
		if existing, _ := h.repo.GetTask(refID); existing != nil {
			carryOld = existing
			carryDue = existing.DueDate
			if strings.TrimSpace(existing.DueDate) == "" || strings.TrimSpace(existing.WorkDate) == strings.TrimSpace(existing.DueDate) {
				carryDue = date
			}
			if err := h.requireDelayReasonOnDateMove(c, existing, date, carryDue); err != nil {
				return err
			}
		}
		if err := h.guardMntVisitYear("task", refID, date); err != nil {
			return err
		}
		if err := placeTaskMovingSegments(c, h.repo, refID, date, start, end); err != nil {
			if errors.Is(err, errSegDate) {
				return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=seg_date"))
			}
			return err
		}
		h.recordDelayIfDateMoved(c, carryOld, date, carryDue)
		h.applyPlanWorkPlace(c, refID)
		if t, _ := h.repo.GetTask(refID); t != nil {
			h.syncVisitDateFromTask(t.SourceType, t.SourceID, date)
		}
		openedTaskID = refID
	case model.WBSourceAS, model.WBSourceMaintenance:
		if err := h.guardMntVisitYear(kind, refID, date); err != nil {
			return err
		}
		existing, err := h.repo.GetTaskBySource(kind, refID)
		if err != nil {
			return err
		}
		if existing != nil {
			if err := placeTaskMovingSegments(c, h.repo, existing.TaskID, date, start, end); err != nil {
				if errors.Is(err, errSegDate) {
					return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=seg_date"))
				}
				return err
			}
			h.syncVisitDateFromTask(kind, refID, date)
			openedTaskID = existing.TaskID
			break
		}
		t, err := h.buildSourceTask(kind, refID, date, start, end, dur,
			assignee, strings.TrimSpace(c.FormValue("title")))
		if err != nil {
			return err
		}
		if strings.TrimSpace(assignee) != strings.TrimSpace(h.sourceAssignee(kind, refID)) {
			t.AssigneeSource = model.WBAssigneeSourceManual
		}
		if assigneeUID != "" {
			t.AssigneeUserID = assigneeUID
		}
		if strings.TrimSpace(t.OrgID) == "" || t.OrgID == repository.OrgAll {
			org, oerr := resolveInsertOrg(c)
			if oerr != nil {
				return oerr
			}
			t.OrgID = org
		}
		if err := h.repo.CreateTask(t); err != nil {
			return err
		}
		h.syncVisitDateFromTask(kind, refID, date)
		openedTaskID = t.TaskID
		createdNew = true
	default:
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=place"))
	}
	if openedTaskID != "" {
		if err := h.commitPendingInterrupt(c, openedTaskID, createdNew); err != nil {
			return overlapDone(err)
		}
	}
	if openedTaskID != "" {
		if t, err := h.repo.GetTask(openedTaskID); err != nil {
			return err
		} else if t != nil {
			old := strings.TrimSpace(t.Assignee)
			if strings.TrimSpace(c.FormValue("assignee_multi")) == "1" && !sel.Empty() {
				if err := h.saveSelectionOnTask(openedTaskID, sel); err != nil {
					return err
				}
				if fresh, ferr := h.repo.GetTask(openedTaskID); ferr == nil && fresh != nil {
					t = fresh
				}
			}
			if strings.TrimSpace(assignee) != "" && strings.TrimSpace(t.Assignee) != strings.TrimSpace(assignee) {
				if err := h.repo.SetTaskAssignee(openedTaskID, assignee); err != nil {
					return err
				}
				t.Assignee = strings.TrimSpace(assignee)
			}
			if old != strings.TrimSpace(t.Assignee) {
				recordTaskNotice(h.notices, c, t, old)
			}
		}
	}
	// AS·정기점검은 배치 후 업무 등록 화면으로 이동한다.
	if (kind == model.WBSourceAS || kind == model.WBSourceMaintenance) && openedTaskID != "" {
		back := redirectBack(c, "")
		return c.Redirect(http.StatusSeeOther,
			"/workboard/tasks/"+openedTaskID+"?ok=place&back="+url.QueryEscape(back))
	}
	return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=place"))
}

func (h *WorkboardHandler) sourceAssignee(kind, refID string) string {
	switch kind {
	case model.WBSourceAS:
		if as, err := h.asRepo.GetByID(repository.OrgAll, refID); err == nil && as != nil {
			return strings.TrimSpace(as.AssignedTo)
		}
	case model.WBSourceMaintenance:
		if v, err := h.mntRepo.GetVisit(refID); err == nil && v != nil {
			return strings.TrimSpace(v.Assignee)
		}
	}
	return ""
}

// buildSourceTask AS·정기점검 원본에서 업무 행을 만든다.
func (h *WorkboardHandler) buildSourceTask(kind, refID, date, start, end string, dur int, assignee, titleOverride string) (*model.WorkTask, error) {
	t := &model.WorkTask{
		WorkDate:    date,
		StartTime:   start,
		EndTime:     end,
		DurationMin: dur,
		Status:      model.WBTaskWaiting,
		Priority:    model.WBPriorityNormal,
		Assignee:    assignee,
		SourceType:  kind,
		SourceID:    refID,
	}
	switch kind {
	case model.WBSourceAS:
		t.WorkType = model.WBWorkAS
		as, err := h.asRepo.GetByID(repository.OrgAll, refID)
		if err != nil || as == nil {
			return nil, echo.ErrNotFound
		}
		t.Title = model.FormatASWorkTitle(as.OrgName, as.ASNumber)
		t.Description = as.Symptom
		t.DueDate = as.VisitScheduledDate
		if t.DueDate == "" {
			t.DueDate = date
		}
		if t.Assignee == "" {
			t.Assignee = as.AssignedTo
		}
		t.AssigneeSource = model.WBAssigneeSourceAS
		t.CustomerID = as.CustomerID
	case model.WBSourceMaintenance:
		t.WorkType = model.WBWorkMaintenance
		v, err := h.mntRepo.GetVisit(refID)
		if err != nil || v == nil {
			return nil, echo.ErrNotFound
		}
		name := v.ShortName
		if name == "" {
			name = v.OrgName
		}
		num := mntVisitNumber(*v)
		t.Title = model.FormatMaintenanceWorkTitle(name, num)
		t.Description = model.FormatMaintenanceDescription(v.ProductType, name)
		t.DueDate = v.VisitDate
		if t.DueDate == "" {
			t.DueDate = date
		}
		if t.Assignee == "" {
			t.Assignee = v.Assignee
		}
		if v.Completed {
			t.Status = model.WBTaskComplete
			t.Progress = 100
		}
	}
	if titleOverride != "" {
		t.Title = titleOverride
	}
	return t, nil
}

// autoPlacePlanned 기간 안 배정일(work_date)이 있고 시간만 비어 있는 업무를 07:00부터 올린다.
// ×로 배정일을 비운 건·아직 올리지 않은 건은 대기열에 두고 다시 올리지 않는다.
func (h *WorkboardHandler) autoPlacePlanned(from, to, orgID string) (int, error) {
	n := 0
	all, err := h.repo.ListTasksNeedingAutoPlaceForOrg(from, to, orgID)
	if err != nil {
		return 0, err
	}
	for _, t := range all {
		if t.StartTime != "" || t.Status == model.WBTaskComplete {
			continue
		}
		planned := strings.TrimSpace(t.WorkDate)
		if planned == "" || planned < from || planned > to {
			continue
		}
		dur := t.DurationMin
		if dur <= 0 {
			dur = 30
		}
		start, end, err := h.repo.NextFreeSlotForAssignee(planned, t.Assignee, dur, t.TaskID)
		if err != nil {
			return n, err
		}
		if start == "" {
			continue // 같은 담당자 일정 포화 — 겹쳐 올리지 않음
		}
		if err := h.repo.PlaceTask(t.TaskID, planned, start, end); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Unschedule 일정표에서 카드를 내린다.
func (h *WorkboardHandler) Unschedule(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	taskID := strings.TrimSpace(c.FormValue("task_id"))
	if taskID == "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=place"))
	}
	if t, _ := h.repo.GetTask(taskID); t != nil {
		if err := denyOtherOrgTask(c, t); err != nil {
			return err
		}
		if err := denyUnlessCanEditTask(c, t); err != nil {
			return err
		}
		d := t.WorkDate
		if d == "" {
			d = t.DueDate
		}
		if d != "" && !h.canEditRegisterDate(c, d) {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=past"))
		}
	}
	if err := h.repo.UnplaceTask(taskID); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=unplace"))
}

// addMinutesHHMM HH:MM 에 분을 더한다. 업무시간 끝을 넘지 않는다.
func addMinutesHHMM(hhmm string, add int) string {
	var hh, mm int
	if _, err := fmt.Sscanf(hhmm, "%d:%d", &hh, &mm); err != nil {
		return hhmm
	}
	total := hh*60 + mm + add
	if max := workdayEndHour * 60; total > max {
		total = max
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

// todayWaitingFromPalette 오늘 예정일(PlannedDay)인 AS·정기점검·행정/지원을 오늘예정업무로 합친다.
func todayWaitingFromPalette(today string, as, mnt, admin []model.WBCard, seenSource, seenTask map[string]bool, extra ...[]model.WBCard) []model.WorkTask {
	var out []model.WorkTask
	add := func(c model.WBCard) {
		if strings.TrimSpace(c.PlannedDay) != today {
			return
		}
		if c.TaskID != "" && seenTask[c.TaskID] {
			return
		}
		key := ""
		switch c.Kind {
		case model.WBSourceAS:
			key = model.WBSourceAS + ":" + c.RefID
		case model.WBSourceMaintenance:
			key = model.WBSourceMaintenance + ":" + c.RefID
		}
		if key != "" && seenSource[key] {
			return
		}
		t := model.WBCardAsWaitingTask(c)
		out = append(out, t)
		if c.TaskID != "" {
			seenTask[c.TaskID] = true
		}
		if key != "" {
			seenSource[key] = true
		}
	}
	for _, c := range as {
		add(c)
	}
	for _, c := range mnt {
		add(c)
	}
	for _, c := range admin {
		add(c)
	}
	for _, group := range extra {
		for _, c := range group {
			add(c)
		}
	}
	return out
}

// waitingActionChecks 다음 확인일이 오늘인 회신 대기 행동 → 칸반 「할 일」. 일정표에는 올리지 않는다(§13.8).
func waitingActionChecks(today string, repo *repository.WBRepo, seenTask map[string]bool) []model.WorkTask {
	if repo == nil {
		return nil
	}
	actions, err := repo.ListWaitingActionsDueCheck(today)
	if err != nil || len(actions) == 0 {
		return nil
	}
	var out []model.WorkTask
	for _, a := range actions {
		parent, _ := repo.GetTask(a.TaskID)
		if parent == nil || !model.IsAdminGTDTask(*parent) {
			continue
		}
		if parent.Status == model.WBTaskCancelled || parent.Status == model.WBTaskComplete {
			continue
		}
		title := "확인: " + a.Title
		if a.WaitParty != "" {
			title += " · " + a.WaitParty
		}
		out = append(out, model.WorkTask{
			TaskID:      "wa:" + a.ActionID,
			WorkType:    parent.WorkType,
			Title:       title,
			Description: a.WaitRequest,
			DueDate:     today,
			WorkDate:    today,
			Status:      model.WBTaskWaiting,
			Priority:    model.WBPriorityNormal,
			Assignee:    firstNonEmpty(a.Assignee, parent.Assignee),
			BoardHref:   "/workboard/tasks/" + parent.TaskID,
		})
	}
	return out
}

func applyWorkboardSourceStatus(t model.WorkTask, asStatus map[string]string, mntDone map[string]bool) (model.WorkTask, bool) {
	if t.SourceType == model.WBSourceAS {
		mapped := model.MapASStatusToWB(asStatus[t.SourceID])
		if mapped == "" {
			return t, false
		}
		t.Status = mapped
	} else if t.SourceType == model.WBSourceMaintenance && mntDone[t.SourceID] {
		t.Status = model.WBTaskComplete
	}
	if model.IsAdminGTDTask(t) && t.Status == model.WBTaskCancelled {
		return t, false
	}
	return t, true
}

func (h *WorkboardHandler) boardData(c echo.Context, view string) (map[string]interface{}, error) {
	today := time.Now().Format(dateLayout)
	tasks, err := h.repo.ListTasksOnDate(today)
	if err != nil {
		return nil, err
	}

	_ = h.repo.BackfillMaintenanceTaskStatuses()

	// AS·정기점검 원본 상태로 표시 상태 보정
	var asIDs, mntIDs []string
	for _, t := range tasks {
		switch t.SourceType {
		case model.WBSourceAS:
			if t.SourceID != "" {
				asIDs = append(asIDs, t.SourceID)
			}
		case model.WBSourceMaintenance:
			if t.SourceID != "" {
				mntIDs = append(mntIDs, t.SourceID)
			}
		}
	}
	asStatus, _ := h.repo.ASStatusesByIDs(asIDs)
	mntDone, _ := h.repo.MaintenanceCompletedByIDs(mntIDs)

	var board []model.WorkTask
	seenSource := map[string]bool{}
	seenTask := map[string]bool{}
	for _, t := range tasks {
		ok := false
		t, ok = applyWorkboardSourceStatus(t, asStatus, mntDone)
		if !ok {
			continue
		}
		board = append(board, t)
		seenTask[t.TaskID] = true
		if t.SourceType != "" && t.SourceID != "" {
			seenSource[t.SourceType+":"+t.SourceID] = true
		}
	}

	// 오늘 예정인데 아직 work_tasks에 없거나 날짜가 비어 빠진 AS·정기점검·행정/지원 합치기
	asCards, mntCards, adminCards, salesCards, _, err := h.registerPalette(currentOrg(c), false)
	if err != nil {
		return nil, err
	}
	workCards, _ := h.paletteWorkCards(currentOrg(c))
	board = append(board, todayWaitingFromPalette(today, asCards, mntCards, adminCards, seenSource, seenTask, salesCards, workCards)...)
	board = append(board, waitingActionChecks(today, h.repo, seenTask)...)

	h.attachProjectWorkSites(board)
	projects, err := h.repo.ListProjects(false)
	if err != nil {
		return nil, err
	}
	workProjects, _ := h.repo.ListWorkPickProjects(currentOrg(c))

	summary := model.WBSummary{}
	byWorkType := map[string][]model.WorkTask{
		model.WBWorkMaintenance: {},
		model.WBWorkAS:          {},
		model.WBWorkAdmin:       {},
		model.WBWorkSales:       {},
		model.WBWorkProjectWork: {},
	}
	byStatus := map[string][]model.WorkTask{
		model.WBTaskWaiting:    {},
		model.WBTaskInProgress: {},
		model.WBTaskComplete:   {},
	}
	for _, t := range board {
		statusBucket := model.WBKanbanBucket(t.Status)
		if statusBucket == "" {
			continue
		}
		// 95-215 규칙 O: 미완료 카드의 담당이 그 업무 조직 소속이 아니면 이름을 감춘다(구 칸반도 같은 규칙).
		if h.userRepo != nil && !taskClosed(&t) && h.userRepo.NeedsReassign(t.OrgID, t.Assignee, false) {
			t.Assignee, t.AssigneeReassign = "", true
		}
		summary.TotalTasks++
		byStatus[statusBucket] = append(byStatus[statusBucket], t)
		switch statusBucket {
		case model.WBTaskWaiting:
			summary.Waiting++
		case model.WBTaskInProgress:
			summary.InProgress++
		case model.WBTaskComplete:
			summary.Complete++
		}
		// 완료 건은 「완료」열에만 두고, 유형 열에는 미완료만 둔다
		if statusBucket != model.WBTaskComplete {
			typeBucket := model.WBWorkTypeBucket(t.WorkType)
			byWorkType[typeBucket] = append(byWorkType[typeBucket], t)
			switch typeBucket {
			case model.WBWorkAS:
				summary.AS++
			case model.WBWorkMaintenance:
				summary.Maintenance++
			case model.WBWorkSales:
				summary.Sales++
			case model.WBWorkProjectWork:
				summary.ProjectWork++
			default:
				summary.Admin++
			}
		}
		if t.Priority == model.WBPriorityUrgent {
			summary.Urgent++
		}
	}
	for _, p := range projects {
		if p.Status != model.WBProjectArchived {
			summary.ProjectCount++
		}
	}
	assignees := listAssignableForPicker(h.userRepo, c)
	customers, _ := h.customerRepo.ListParties()
	contractTypes, _ := h.codeRepo.ActiveByGroup("project_contract_type")
	billingTypes, _ := h.codeRepo.ActiveByGroup("project_billing_type")

	modalRedirect := "/workboard/kanban"
	if view == "list" {
		modalRedirect = "/workboard/tasks"
	}
	if gid := strings.TrimSpace(c.QueryParam("work_group_id")); gid != "" {
		board = filterTasksByWorkGroup(board, gid)
	}
	wgItems, wgJSON := h.workGroupPicks(c)
	data := map[string]interface{}{
		"Title":           "일일 업무 현황",
		"Active":          NavWorkPlan,
		"View":            view,
		"Summary":         summary,
		"Tasks":           board,
		"ByWorkType":      byWorkType,
		"ByStatus":        byStatus,
		"Projects":        projects,
		"WorkProjects":    workProjects,
		"Assignees":       assignees,
		"Customers":       customers,
		"ContractTypes":   contractTypes,
		"BillingTypes":    billingTypes,
		"ASCards":         asCards,
		"MntCards":        mntCards,
		"Date":            today,
		"TodayLabel":      today,
		"ModalRedirect":   modalRedirect,
		"CanWrite":        canWriteWorkboard(c),
		"FlashOK":         c.QueryParam("ok"),
		"FlashErr":        c.QueryParam("err"),
		"WorkGroups":      wgItems,
		"WorkGroupsJSON":  wgJSON,
		"WorkGroupFilter": strings.TrimSpace(c.QueryParam("work_group_id")),
	}
	attachWorkSubmitToken(data)
	attachNewWorkAssigneePicker(c, h.userRepo, data)
	return data, nil
}

func (h *WorkboardHandler) CreateProject(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	p := ParseWorkProjectForm(c)
	if p.Name == "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=name"))
	}
	org, err := resolveInsertOrg(c)
	if err != nil {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=org"))
	}
	p.OrgID = org
	if err := h.repo.CreateProject(p); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=project"))
}

func (h *WorkboardHandler) CreateTask(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	workType := strings.TrimSpace(c.FormValue("work_type"))
	sourceID := strings.TrimSpace(c.FormValue("source_id"))
	expandSiteIDsCSV(c) // 95-258: 일괄 선택한 사이트(site_ids)를 site_id 로 푼다
	// 95-257: 연결 대상·업무 구성·공동 작업 공통 필드를 저장 전에 검사한다(쓰기 없음).
	if err := h.prepareCompose(c); err != nil {
		return err
	}
	if workType == model.WBWorkProjectWork {
		return h.createProjectWork(c)
	}

	workDate, dueDate, start, end, dur, schedOK := parseRequiredSchedule(c)
	if !schedOK {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=time"))
	}
	if dueBeforeWork(workDate, dueDate) {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=date_order"))
	}
	if !h.canEditRegisterDate(c, workDate) {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=past"))
	}

	sel, selErr := h.taskSelectionFromForm(c, false)
	if selErr != nil {
		return rejectPickerErr(c, selErr, redirectBack(c, ""))
	}

	// AS·정기점검 일일업무 — 원본을 골라 업무 고유번호를 부여하고 업무 화면으로 이동
	if workType == model.WBWorkAS || workType == model.WBWorkMaintenance {
		kind := workType
		batchIDs := []string{}
		if sourceID != "" {
			batchIDs = append(batchIDs, sourceID)
		}
		extraSites := formNamedIDList(c, "site_id")
		if kind == model.WBWorkAS {
			batchIDs = uniqueNonEmptyIDs(append(batchIDs, formNamedIDList(c, "extra_as_id", "source_id")...))
		}
		if len(batchIDs) == 0 {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=task"))
		}
		mode := parseMultiSiteMode(c, len(batchIDs)+len(extraSites))
		if kind == model.WBWorkAS && len(batchIDs) > 1 {
			res, err := h.RegisterWorkBatch(c, kind, batchIDs, mode, sel, workDate, dueDate, start, end, dur)
			if err != nil {
				return overlapDone(err)
			}
			return h.respondWorkBatch(c, res)
		}
		sourceID = batchIDs[0]
		if kind == model.WBWorkMaintenance {
			resolved, rerr := h.resolveMntSourceID(c, sourceID, workDate, sel)
			if rerr != nil {
				return echo.NewHTTPError(http.StatusBadRequest, rerr.Error())
			}
			sourceID = resolved
			batchIDs[0] = resolved
		}
		if err := h.guardMntVisitYear(kind, sourceID, workDate); err != nil { // 95-285
			return err
		}
		if existing, _ := h.repo.GetTaskBySource(kind, sourceID); existing != nil {
			owner := strings.TrimSpace(sel.PrimaryName)
			if owner == "" {
				owner = strings.TrimSpace(c.FormValue("assignee"))
			}
			if owner == "" {
				owner = strings.TrimSpace(existing.Assignee)
			}
			supports := parseSupportMembers(c, owner)
			if len(sel.People) > 1 {
				for _, p := range sel.People {
					if p.Role == model.WBMemberSupport {
						supports = append(supports, model.WorkTaskMember{Assignee: p.Name, UserID: p.UserID, Role: p.Role, DurationMin: p.DurationMin})
					}
				}
			}
			if err := denyOtherOrgTask(c, existing); err != nil {
				return err
			}
			if err := checkAssigneeOrDecide(h.userRepo, repository.OrgDecisionTask, existing.TaskID, taskOrgID(c, existing), owner, "", existing.Assignee); err != nil {
				return err
			}
			if err := h.rejectIfOverlap(c, workDate, start, end, existing.TaskID, occupancyNames(owner, supports)); err != nil {
				return overlapDone(err)
			}
			if err := placeTaskMovingSegments(c, h.repo, existing.TaskID, workDate, start, end); err != nil {
				if errors.Is(err, errSegDate) {
					return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=seg_date"))
				}
				return err
			}
			if err := h.commitPendingInterrupt(c, existing.TaskID, false); err != nil {
				return overlapDone(err)
			}
			if dueDate != "" {
				_ = h.repo.SetTaskDueDate(existing.TaskID, dueDate)
			}
			if owner != strings.TrimSpace(existing.Assignee) {
				_ = h.repo.SetTaskAssignee(existing.TaskID, owner)
				existing.Assignee = owner
				recordTaskNotice(h.notices, c, existing, "")
			}
			if got, _ := h.repo.GetTask(existing.TaskID); got != nil {
				got.Assignee = owner
				if err := h.applyWorkGroupForm(c, got); err != nil {
					return err
				}
				if err := h.repo.UpdateTask(got); err != nil {
					return err
				}
			}
			_ = h.saveSupportMembers(c, existing.TaskID, owner)
			if !sel.Empty() {
				_ = h.saveSelectionOnTask(existing.TaskID, sel)
			}
			h.syncVisitDateFromTask(kind, sourceID, workDate)
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=place"))
		}
		ownerName := strings.TrimSpace(sel.PrimaryName)
		if ownerName == "" {
			ownerName = strings.TrimSpace(c.FormValue("assignee"))
		}
		t, err := h.buildSourceTask(kind, sourceID, workDate, start, end, dur, ownerName, "")
		if err != nil {
			return err
		}
		if dueDate != "" {
			t.DueDate = dueDate
		}
		if t.DueDate == "" && !dueUndeterminedFromForm(c) {
			t.DueDate = workDate
		}
		st, pr := createTaskStatusPriority(c)
		t.Status = st
		t.Priority = pr
		applySelectionToTask(t, sel)
		if err := h.rejectIfOverlap(c, workDate, start, end, "", occupancyNames(t.Assignee, parseSupportMembers(c, t.Assignee))); err != nil {
			return overlapDone(err)
		}
		org, oerr := resolveInsertOrg(c)
		if oerr != nil {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=org"))
		}
		t.OrgID = org
		if err := checkAssigneeInOrg(h.userRepo, t.OrgID, t.Assignee, "", ""); err != nil {
			return err
		}
		if err := h.applyWorkGroupForm(c, t); err != nil {
			return err
		}
		if requiresAssigneeChoice(c) && !assigneeFilled(t.Assignee, t.AssigneeUserID, t.WorkGroupID) {
			return rejectAssigneeRequired(c, redirectBack(c, ""))
		}
		if err := h.createTaskCommon(c, t); err != nil {
			return err
		}
		if err := h.applyLinkAfterSourceCreate(c, t); err != nil { // 95-257
			return err
		}
		if err := h.applyPendingInterrupt(c, t.TaskID); err != nil {
			return overlapDone(err)
		}
		h.applyPlanWorkPlace(c, t.TaskID)
		if err := h.saveSupportMembers(c, t.TaskID, t.Assignee); err != nil {
			return err
		}
		if err := h.saveWorkItemsFromForm(c, t.TaskID); err != nil {
			setFlashErrCookie(c, err.Error())
			return c.Redirect(http.StatusSeeOther, taskPagePath(t.TaskID, false)+"?err=item")
		}
		if !sel.Empty() {
			_ = h.saveSelectionOnTask(t.TaskID, sel)
		}
		if kind == model.WBWorkMaintenance && len(extraSites) > 0 {
			if mode == "joint" {
				sites := extraSites
				if strings.TrimSpace(t.CustomerID) != "" {
					sites = uniqueNonEmptyIDs(append([]string{t.CustomerID}, extraSites...))
				}
				_ = h.repo.ReplaceTaskSites(t.TaskID, sites)
			} else {
				for _, cid := range extraSites {
					if strings.TrimSpace(cid) == "" || cid == t.CustomerID {
						continue
					}
					vid, err := h.ensureMntVisitForCustomer(c, cid, workDate, sel)
					if err != nil || vid == "" {
						continue
					}
					_, _ = h.RegisterWorkBatch(c, kind, []string{vid}, "separate", sel, workDate, dueDate, start, end, dur)
				}
			}
		}
		h.syncVisitDateFromTask(kind, sourceID, workDate)
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=task"))
	}

	progress := 0
	if p := strings.TrimSpace(c.FormValue("progress")); p != "" {
		fmtScanInt(p, &progress)
	}
	if progress > 100 {
		progress = 100
	}
	workType = model.NormalizeDirectWorkType(workType)
	submitTok := strings.TrimSpace(c.FormValue("submit_token"))
	if _, ok := lookupWorkSubmitToken(submitTok); ok {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, planSaveSummaryQuery(1, 0, 0)))
	}
	if dueDate == "" && !dueUndeterminedFromForm(c) {
		dueDate = workDate
	}
	if dueUndeterminedFromForm(c) {
		if model.FormatNoDateReason(c.FormValue("no_date_reason"), c.FormValue("no_date_detail")) == "" {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=task"))
		}
		dueDate = ""
	}
	st, pr := createTaskStatusPriority(c)
	t := &model.WorkTask{
		WorkType:     workType,
		ProjectID:    strings.TrimSpace(c.FormValue("project_id")),
		Title:        strings.TrimSpace(c.FormValue("title")),
		Description:  strings.TrimSpace(c.FormValue("description")),
		DueDate:      dueDate,
		WorkDate:     workDate,
		StartTime:    start,
		EndTime:      end,
		DurationMin:  dur,
		Status:       st,
		Priority:     pr,
		Assignee:     strings.TrimSpace(firstNonEmpty(sel.PrimaryName, c.FormValue("assignee"))),
		Tags:         strings.TrimSpace(c.FormValue("tags")),
		Progress:     progress,
		ParentTaskID: strings.TrimSpace(c.FormValue("parent_task_id")),
	}
	applyCustomerForm(t, c)
	applySelectionToTask(t, sel)
	if t.Title == "" || (t.DueDate == "" && !dueUndeterminedFromForm(c)) {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=task"))
	}
	if code := applySupportProjectForm(c, t); code != "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err="+code))
	}
	if err := h.assertProjectLinkable(c, t.ProjectID); err != nil {
		return err
	}
	if err := h.checkPostedPackageSites(c, t.ProjectID); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	supports := parseSupportMembers(c, t.Assignee)
	if len(supports) > 0 && t.Assignee == "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=owner"))
	}
	planDates := collectPlanDatesFromForm(c, t.WorkDate, t.DueDate, h.holidayYearMissing())
	if err := h.rejectIfOverlapDates(c, planDates, t.StartTime, t.EndTime, "", occupancyNames(t.Assignee, supports)); err != nil {
		return overlapDone(err)
	}
	org, oerr := resolveInsertOrg(c)
	if oerr != nil {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=org"))
	}
	t.OrgID = org
	if err := checkAssigneeInOrg(h.userRepo, t.OrgID, t.Assignee, "", ""); err != nil {
		return err
	}
	if err := checkAssigneeNamesInOrg(h.userRepo, t.OrgID, occupancyNames("", supports), nil); err != nil {
		return err
	}
	if err := h.applyWorkGroupForm(c, t); err != nil {
		return err
	}
	if requiresAssigneeChoice(c) && !assigneeFilled(t.Assignee, t.AssigneeUserID, t.WorkGroupID) {
		return rejectAssigneeRequired(c, redirectBack(c, ""))
	}
	if recent, _ := h.repo.FindRecentDirectTask(t.OrgID, t.Title, t.Assignee, t.WorkType, t.WorkDate, workSubmitRecentWindow); recent != nil {
		rememberWorkSubmitToken(submitTok, recent.TaskID)
		return c.Redirect(http.StatusSeeOther, redirectBack(c, planSaveSummaryQuery(1, 0, 0)))
	}
	split, err := h.persistNewTask(c, t)
	if err != nil {
		if q := subtaskErrQuery(err); q != "" {
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err="+q))
		}
		if splitErr := err.Error(); strings.Contains(splitErr, "나누") {
			setFlashErrCookie(c, splitErr)
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=split"))
		}
		return err
	}
	rememberWorkSubmitToken(submitTok, t.TaskID)
	if err := h.bindPostedPlan(c, t.TaskID, t.ProjectID); err != nil {
		setFlashErrCookie(c, err.Error())
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=plan"))
	}
	if err := h.applyPendingInterrupt(c, t.TaskID); err != nil {
		return overlapDone(err)
	}
	h.applyPlanWorkPlace(c, t.TaskID)
	uid, name, on := stampOnBehalf(c, t.AssigneeUserID, t.Assignee)
	_ = h.repo.StampActedBy(t.TaskID, uid, name, on)
	recordTaskNotice(h.notices, c, t, "")
	if err := h.saveSupportMembers(c, t.TaskID, t.Assignee); err != nil {
		return err
	}
	if err := h.applyCollabFromForm(c, t.TaskID); err != nil { // 95-225 공동 작업
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err="+url.QueryEscape("업무는 등록했지만 공동 작업을 저장하지 못했습니다: "+err.Error())))
	}
	if err := h.saveWorkItemsFromForm(c, t.TaskID); err != nil {
		setFlashErrCookie(c, err.Error())
		return c.Redirect(http.StatusSeeOther, taskPagePath(t.TaskID, false)+"?err=item")
	}
	if !sel.Empty() {
		_ = h.saveSelectionOnTask(t.TaskID, sel)
	}
	if !split { // 95-262 #3: 그룹 업무는 구성원별 카드
		if err := h.repo.SyncGroupMemberTasks(t); err != nil {
			log.Printf("그룹 구성원 업무 생성 실패 %s: %v", t.TaskID, err)
		}
	}
	if !split && (t.WorkType == model.WBWorkAdmin || t.WorkType == model.WBWorkSupport) {
		_ = c.Request().ParseForm()
		siteIDs := c.Request().Form["site_id"]
		if err := h.saveAdminTaskSites(c, t, siteIDs); err != nil {
			return err
		}
	}
	if !split && (t.WorkType == model.WBWorkAdmin || t.WorkType == model.WBWorkSupport || t.WorkType == model.WBWorkSales) {
		_ = h.repo.ReplaceTaskAssets(t.TaskID, formAssetIDs(c))
	}
	h.applyTrackProgressFromForm(c, t)
	skip := overlapSkipDateSet(c)
	if mode := strings.TrimSpace(c.FormValue("sub_mode")); mode != "" {
		dates, err := collectDatesFromForm(mode, c.FormValue("daily_from"), c.FormValue("daily_to"), c.FormValue("sub_dates"))
		if err == nil && len(dates) > 0 {
			_, _ = h.repo.CreateSubtasks(t, filterSkippedDates(dates, skip))
		}
	}
	if applied, code := applyRecurrenceFromForm(c, h.repo, t, h.holidayYearMissing()); code != "" {
		_ = h.repo.DeleteTaskLogged(t.TaskID, "반복 생성 실패 롤백")
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err="+code))
	} else if applied {
		return c.Redirect(http.StatusSeeOther, "/workboard/tasks/"+t.TaskID+"?ok=rec_gen")
	}
	placed := 1
	if n := len(filterSkippedDates(planDates, skip)); n > 0 {
		placed = n
	}
	return c.Redirect(http.StatusSeeOther, redirectBack(c, planSaveSummaryQuery(placed, pendingSplitCount(c), len(skip))))
}

// dueBeforeWork 종료일(due_date)이 시작일(work_date)보다 앞이면 true. 한쪽이 비면 검사하지 않는다.
func dueBeforeWork(workDate, dueDate string) bool {
	w := strings.TrimSpace(workDate)
	d := strings.TrimSpace(dueDate)
	if w == "" || d == "" {
		return false
	}
	return d < w
}

// parseRequiredSchedule 업무 시작일·시작·종료(필수). 업무 종료일(due)은 비어 있을 수 있다(원본 일정·미정).
func parseRequiredSchedule(c echo.Context) (workDate, dueDate, start, end string, dur int, ok bool) {
	workDate = strings.TrimSpace(c.FormValue("work_date"))
	dueDate = strings.TrimSpace(c.FormValue("due_date"))
	if workDate != "" {
		if d, err := model.ParseAppDate(workDate); err != nil {
			return "", "", "", "", 0, false
		} else {
			workDate = d
		}
	}
	if dueDate != "" {
		if d, err := model.ParseAppDate(dueDate); err != nil {
			return "", "", "", "", 0, false
		} else {
			dueDate = d
		}
	}
	start = strings.TrimSpace(c.FormValue("start_time"))
	end = strings.TrimSpace(c.FormValue("end_time"))
	dur = 30
	if d := strings.TrimSpace(c.FormValue("duration_min")); d != "" {
		fmtScanInt(d, &dur)
	}
	if start == "" || end == "" {
		return "", "", "", "", 0, false
	}
	end, dur = parseDurationForm(start, end, c.FormValue("duration_min"), dur)
	if workDate == "" {
		workDate = dueDate
	}
	if workDate == "" {
		return "", "", "", "", 0, false
	}
	return workDate, dueDate, start, end, dur, true
}

// SaveTaskAssets 업무 상세에서 설치자산만 저장한다. 원본이 있는 업무는 접수·점검 쪽을 유지한다.
func (h *WorkboardHandler) SaveTaskAssets(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	id := strings.TrimSpace(c.Param("id"))
	existing, err := h.repo.GetTask(id)
	if err != nil || existing == nil {
		return echo.ErrNotFound
	}
	if err := denyOtherOrgTask(c, existing); err != nil {
		return err
	}
	if handled, err := denyUnlessCanEditRegistration(c, existing); err != nil || handled {
		return err
	}
	if strings.TrimSpace(existing.SourceType) != "" {
		return echo.NewHTTPError(http.StatusBadRequest, "원본이 있는 업무의 자산은 여기서 바꾸지 않습니다")
	}
	if err := h.repo.ReplaceTaskAssets(existing.TaskID, formAssetIDs(c)); err != nil {
		return err
	}
	if strings.Contains(c.Request().Header.Get("Accept"), "application/json") {
		return c.JSON(http.StatusOK, map[string]bool{"ok": true})
	}
	return c.Redirect(http.StatusSeeOther, "/workboard/tasks/"+existing.TaskID+"/edit?ok=saved")
}

// UpdateTask 업무 화면에서 배정일·시간·상태 등 수정
func (h *WorkboardHandler) UpdateTask(c echo.Context) error {
	expandSiteIDsCSV(c) // 95-258
	id := c.Param("id")
	existing, err := h.repo.GetTask(id)
	if err != nil || existing == nil {
		return echo.ErrNotFound
	}
	if err := denyOtherOrgTask(c, existing); err != nil {
		return err
	}
	registerScope := strings.TrimSpace(c.FormValue("scope")) == "register"
	if registerScope {
		if handled, err := denyUnlessCanEditRegistration(c, existing); err != nil || handled {
			return err
		}
	} else if err := denyUnlessCanEditTask(c, existing); err != nil {
		return err
	}
	workDate, dueDate, start, end, dur, schedOK := parseRequiredSchedule(c)
	adminGTD := model.IsAdminGTDTask(*existing)
	if !registerScope {
		workDate, dueDate, start, end, dur = existing.WorkDate, existing.DueDate, existing.StartTime, existing.EndTime, existing.DurationMin
		schedOK = true
	}
	if registerScope && !schedOK {
		st := strings.TrimSpace(c.FormValue("start_time"))
		en := strings.TrimSpace(c.FormValue("end_time"))
		if st == "" && en == "" {
			workDate = strings.TrimSpace(c.FormValue("work_date"))
			dueDate = strings.TrimSpace(c.FormValue("due_date"))
			if workDate != "" {
				if d, err := model.ParseAppDate(workDate); err == nil {
					workDate = d
				}
			}
			if dueDate != "" {
				if d, err := model.ParseAppDate(dueDate); err == nil {
					dueDate = d
				}
			}
			start, end, dur = existing.StartTime, existing.EndTime, existing.DurationMin
			if workDate == "" {
				workDate = existing.WorkDate
			}
			if dueDate == "" {
				dueDate = existing.DueDate
			}
			schedOK = true
		}
	}
	if !schedOK {
		if !adminGTD {
			return c.Redirect(http.StatusSeeOther,
				taskPagePath(id, registerScope)+"?err=time&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		dueDate = strings.TrimSpace(c.FormValue("due_date"))
		workDate = strings.TrimSpace(c.FormValue("work_date"))
		start = strings.TrimSpace(c.FormValue("start_time"))
		end = strings.TrimSpace(c.FormValue("end_time"))
		dur = existing.DurationMin
		if start != "" && end != "" {
			end, dur = parseDurationForm(start, end, c.FormValue("duration_min"), dur)
		} else {
			start, end, dur = existing.StartTime, existing.EndTime, existing.DurationMin
			if workDate == "" {
				workDate = existing.WorkDate
			}
		}
	}
	progress := existing.Progress
	if p := strings.TrimSpace(c.FormValue("progress")); p != "" {
		fmtScanInt(p, &progress)
	}
	if progress > 100 {
		progress = 100
	}
	workType := existing.WorkType
	projectID := existing.ProjectID
	title := existing.Title
	if registerScope {
		if t := strings.TrimSpace(c.FormValue("title")); t != "" {
			title = t
		}
		// AS는 구분·원본 고정. 정기점검은 사업명 변경 가능. 행정/지원은 구분·사업명 변경
		if existing.SourceType == model.WBSourceMaintenance {
			projectID = strings.TrimSpace(c.FormValue("project_id"))
		} else if existing.SourceType == "" {
			if existing.WorkType == model.WBWorkProjectWork {
				workType = model.WBWorkProjectWork
				projectID = strings.TrimSpace(c.FormValue("project_id"))
			} else {
				workType = model.NormalizeDirectWorkType(c.FormValue("work_type"))
				projectID = strings.TrimSpace(c.FormValue("project_id"))
			}
		}
	}
	status := strings.TrimSpace(c.FormValue("status"))
	if status == "" {
		status = existing.Status
	}
	priority := strings.TrimSpace(c.FormValue("priority"))
	if priority == "" {
		priority = existing.Priority
	}
	assignee := strings.TrimSpace(c.FormValue("assignee"))
	if assignee == "" {
		assignee = existing.Assignee
	}
	desc := existing.Description
	if registerScope {
		desc = strings.TrimSpace(c.FormValue("description"))
	}
	t := &model.WorkTask{
		TaskID:              existing.TaskID,
		WorkType:            workType,
		WorkSubtype:         existing.WorkSubtype,
		ProjectID:           projectID,
		Title:               title,
		Description:         desc,
		CompleteNote:        existing.CompleteNote,
		DueDate:             dueDate,
		WorkDate:            workDate,
		StartTime:           start,
		EndTime:             end,
		DurationMin:         dur,
		Status:              status,
		Priority:            priority,
		Assignee:            assignee,
		AssigneeUserID:      existing.AssigneeUserID,
		AssigneeSource:      existing.AssigneeSource,
		WorkGroupID:         existing.WorkGroupID,
		OrgID:               existing.OrgID,
		Tags:                strings.TrimSpace(c.FormValue("tags")),
		Progress:            progress,
		SourceType:          existing.SourceType,
		SourceID:            existing.SourceID,
		ParentTaskID:        existing.ParentTaskID,
		CustomerID:          existing.CustomerID,
		CustomerName:        existing.CustomerName,
		ProjectMatchPending: existing.ProjectMatchPending,
	}
	postedPicker := registerScope && strings.TrimSpace(c.FormValue("assignee_multi")) == "1"
	var sel Selection
	if registerScope {
		var selErr error
		// 95-221: 이미 저장된 담당·보조 담당은(조직 밖이어도) 확인 때 그대로 둘 수 있다. 새로 조직 밖 사람을 고르는 것은 종전대로 막는다.
		keep := map[string]bool{}
		if id := strings.TrimSpace(existing.AssigneeUserID); id != "" {
			keep[id] = true
		}
		if ms, err := h.repo.ListMembers(existing.TaskID); err == nil {
			for _, m := range ms {
				if id := strings.TrimSpace(m.UserID); id != "" {
					keep[id] = true
				}
			}
		}
		c.Set("keep_assignee_ids", keep)
		sel, selErr = h.taskSelectionFromForm(c, false)
		if selErr != nil {
			return rejectPickerErr(c, selErr, taskPagePath(id, registerScope)+"?back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		if postedPicker && sel.Empty() {
			// 95-221 ①: 선택기가 비어 올라와도 사용자가 「선택 해제」로 명시적으로 비운 경우(assignee_cleared=1)에만 담당을 비운다.
			// 날짜·시간만 바꾸는 저장이나 선택기 값 누락으로 기존 담당이 조용히 지워지지 않게 한다.
			if c.FormValue("assignee_cleared") == "1" {
				t.Assignee = ""
				t.AssigneeUserID = ""
				t.WorkGroupID = ""
			}
		} else if !sel.Empty() {
			applySelectionToTask(t, sel)
		}
	}
	// 담당 이름이 바뀌었거나, 담당 ID가 「다른 사람」으로 바뀐 때만 수동 지정으로 본다. 같은 사람의 ID만 채워지는 것은 수동 전환이 아니다.
	if strings.TrimSpace(t.Assignee) != strings.TrimSpace(existing.Assignee) ||
		(strings.TrimSpace(t.AssigneeUserID) != strings.TrimSpace(existing.AssigneeUserID) && strings.TrimSpace(existing.AssigneeUserID) != "") {
		t.AssigneeSource = model.WBAssigneeSourceManual
	}
	if registerScope && existing.SourceType == "" {
		applyCustomerForm(t, c)
	}
	if adminGTD && !registerScope {
		applyAdminGTDForm(t, c)
		if code := h.adminGTDErr(id, t.Status, t, c); code != "" {
			return c.Redirect(http.StatusSeeOther,
				"/workboard/tasks/"+id+"?err="+code+"&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		if t.Status == model.WBTaskComplete {
			if n, _ := h.repo.CountOpenSubtasks(id); n > 0 {
				return c.Redirect(http.StatusSeeOther,
					"/workboard/tasks/"+id+"?err=has_subtasks&n="+fmt.Sprintf("%d", n)+"&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
			}
		}
	} else {
		copyAdminGTDFields(t, existing)
	}
	if existing.RecurrenceRole == model.RecurrenceRoleOccurrence {
		t.CompleteNote = strings.TrimSpace(c.FormValue("complete_note"))
		t.CompleteDate = strings.TrimSpace(c.FormValue("complete_date"))
		if t.CompleteNote == "" {
			t.CompleteNote = existing.CompleteNote
		}
		if t.CompleteDate == "" {
			t.CompleteDate = existing.CompleteDate
		}
		if strings.TrimSpace(c.FormValue("occurrence_status")) == model.OccurrenceComplete {
			t.Status = model.WBTaskComplete
		}
	}
	if registerScope && dueUndeterminedFromForm(c) {
		if model.FormatNoDateReason(c.FormValue("no_date_reason"), c.FormValue("no_date_detail")) == "" {
			return c.Redirect(http.StatusSeeOther,
				taskPagePath(id, registerScope)+"?err=due_undetermined&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		dueDate = ""
		t.DueDate = ""
	}
	if t.DueDate == "" && !adminGTD && !dueUndeterminedFromForm(c) {
		t.DueDate = workDate
	}
	if dueBeforeWork(t.WorkDate, t.DueDate) {
		return c.Redirect(http.StatusSeeOther,
			taskPagePath(id, registerScope)+"?err=date_order&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
	}
	if t.DueDate == "" && t.Status != model.WBTaskInbox && !dueUndeterminedFromForm(c) {
		return c.Redirect(http.StatusSeeOther,
			taskPagePath(id, registerScope)+"?err=due_date&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
	}
	supports := parseSupportMembers(c, t.Assignee)
	if !sel.Empty() {
		supports = nil
		for _, p := range sel.People {
			if p.Role == model.WBMemberSupport {
				supports = append(supports, model.WorkTaskMember{
					Assignee: p.Name, UserID: p.UserID, Role: p.Role, DurationMin: p.DurationMin,
				})
			}
		}
	}
	if len(supports) > 0 && t.Assignee == "" {
		return c.Redirect(http.StatusSeeOther,
			taskPagePath(id, registerScope)+"?err=owner&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
	}
	org := taskOrgID(c, existing)
	if registerScope {
		if code := applySupportProjectForm(c, t); code != "" {
			return c.Redirect(http.StatusSeeOther,
				taskPagePath(id, registerScope)+"?err="+code+"&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
	}
	if err := h.assertProjectLinkable(c, t.ProjectID); err != nil {
		return err
	}
	// 95-229: 정기점검 업무의 사업을 바꾸면 방문(원본)에 먼저 쓰고 같은 방문의 업무에 복사한다.
	// 업무에만 쓰면 다음 점검 동기화가 방문의 빈 사업으로 되돌려 「연결해도 다시 미연결」이 된다.
	if existing.SourceType == model.WBSourceMaintenance && strings.TrimSpace(t.ProjectID) != strings.TrimSpace(existing.ProjectID) {
		if _, err := h.repo.WriteThroughSourceProject(existing.TaskID, strings.TrimSpace(t.ProjectID)); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
	}
	if err := checkAssigneeOrDecide(h.userRepo, repository.OrgDecisionTask, id, org, t.Assignee, t.AssigneeUserID, existing.Assignee); err != nil {
		return err
	}
	prevNames := []string{existing.Assignee}
	if existingMembers, err := h.repo.ListMembers(existing.TaskID); err == nil {
		for _, m := range existingMembers {
			prevNames = append(prevNames, m.Assignee)
		}
	}
	if err := checkAssigneeNamesInOrg(h.userRepo, org, occupancyNames(t.Assignee, supports), prevNames); err != nil {
		return err
	}
	if code := h.recurrenceCompleteErr(existing, t, c); code != "" {
		loc := taskPagePath(id, registerScope) + "?err=" + code
		if code == "rec_open" {
			open, _ := h.repo.CountOpenOccurrences(id)
			loc += "&n=" + fmt.Sprintf("%d", open)
		}
		back := strings.TrimSpace(c.FormValue("back"))
		if back != "" {
			loc += "&back=" + url.QueryEscape(back)
		}
		return c.Redirect(http.StatusSeeOther, loc)
	}
	// 95-262 #9: 겹침 안내는 일정(날짜·시각·담당)이 바뀐 저장에서만 한다.
	// 완료·조치 내용만 저장할 때 같은 시간대 다른 업무가 있다고 막으면 3건 이상 겹친 업무를 끝낼 수 없다.
	if t.StartTime != "" && scheduleChangedForOverlap(existing, t, occupancyNames(t.Assignee, supports), prevNames) {
		if err := h.rejectIfOverlap(c, t.WorkDate, t.StartTime, t.EndTime, t.TaskID, occupancyNames(t.Assignee, supports)); err != nil {
			return overlapDone(err)
		}
	}
	if err := h.requireDelayReasonOnDateMove(c, existing, t.WorkDate, t.DueDate); err != nil {
		return err
	}
	if !registerScope {
		if err := h.applyWorkGroupForm(c, t); err != nil {
			return err
		}
	}
	if requiresAssigneeChoice(c) && !assigneeFilled(t.Assignee, t.AssigneeUserID, t.WorkGroupID) {
		return rejectAssigneeRequired(c, taskPagePath(id, registerScope)+"?back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
	}
	if existing.WorkType == model.WBWorkProjectWork {
		if s := model.NormalizeWorkSubtype(c.FormValue("work_subtype")); s != "" {
			t.WorkSubtype = s
		}
		if note := strings.TrimSpace(c.FormValue("complete_note")); note != "" || registerScope {
			t.CompleteNote = note
		}
	}
	if err := applyDateMoveToSegments(c, h.repo, existing, existing.WorkDate, t.WorkDate); err != nil {
		if errors.Is(err, errSegDate) {
			return c.Redirect(http.StatusSeeOther,
				taskPagePath(id, registerScope)+"?err=seg_date&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		return err
	}
	if err := validateActivityKindForm(c); err != nil {
		return err
	}
	// 95-262 #5: 여러 날 업무를 당일에 완료로 저장하면 이후 일정까지 완료가 되므로 선택을 받는다.
	if t.Status == model.WBTaskComplete && existing.Status != model.WBTaskComplete && !registerScope {
		if proceed, err := h.multiDayCompleteGate(c, existing.TaskID, time.Now().Format(dateLayout)); !proceed {
			return err
		}
		if cur, _ := h.repo.GetTask(existing.TaskID); cur != nil {
			t.DueDate = cur.DueDate // 「전체 완료」로 줄어든 종료일을 저장값에 반영
		}
	}
	if existing.SourceType == model.WBSourceMaintenance && t.WorkDate != existing.WorkDate { // 95-285
		if err := h.guardMntVisitYear(model.WBSourceMaintenance, existing.SourceID, t.WorkDate); err != nil {
			return err
		}
	}
	if err := h.repo.UpdateTask(t); err != nil {
		return err
	}
	applyActivityKindForm(c, h.repo, t)
	if registerScope && taskClosed(existing) {
		audit.LogWithReason(audit.ActionUpdate, "work_tasks", "task_id", existing.TaskID, existing.Title,
			existing.Title+" · "+existing.Status, t.Title+" · "+t.Status, registrationAuditReason(existing))
	}
	if existing.SourceType == model.WBSourceAS {
		_ = h.repo.SyncASReceiptStatusFromSplits(existing.SourceID)
	}
	h.recordDelayIfDateMoved(c, existing, t.WorkDate, t.DueDate)
	_ = h.repo.ShiftSegmentDates(t.TaskID, existing.WorkDate, t.WorkDate)
	if err := savePostedActionSegments(c, h.repo, t); err != nil {
		if errors.Is(err, errSegShift) {
			return c.Redirect(http.StatusSeeOther,
				taskPagePath(id, registerScope)+"?err=seg_shift&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
		}
		return err
	}
	if err := h.saveWorkItemsFromForm(c, t.TaskID); err != nil {
		setFlashErrCookie(c, err.Error())
		return c.Redirect(http.StatusSeeOther, taskPagePath(id, registerScope)+"?err=item&back="+url.QueryEscape(strings.TrimSpace(c.FormValue("back"))))
	}
	if registerScope {
		h.applyPlanWorkPlace(c, t.TaskID)
	}
	if err := h.commitPendingInterrupt(c, t.TaskID, false); err != nil {
		return overlapDone(err)
	}
	uid, name, on := stampOnBehalf(c, t.AssigneeUserID, t.Assignee)
	_ = h.repo.StampActedBy(t.TaskID, uid, name, on)
	if existing.WorkType == model.WBWorkProjectWork {
		_ = c.Request().ParseForm()
		siteIDs := c.Request().Form["site_id"]
		if err := h.repo.AssertCustomersActive(siteIDs); err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, err.Error())
		}
		if err := h.repo.ReplaceTaskCustomers(t.TaskID, t.ProjectID, siteIDs); err != nil {
			return err
		}
		if t.Status == model.WBTaskComplete {
			_ = h.repo.SyncSitesOnProjectWorkComplete(t, currentUserID(c))
		}
	}
	if t.WorkType == model.WBWorkAdmin || t.WorkType == model.WBWorkSupport {
		_ = c.Request().ParseForm()
		if err := h.saveAdminTaskSites(c, t, c.Request().Form["site_id"]); err != nil {
			return err
		}
	}
	if registerScope {
		h.applyTrackProgressFromForm(c, t)
	}
	if existing.SourceType == "" && registerScope {
		if strings.TrimSpace(c.FormValue("split_mode")) == "each" && canSplitWork(t) {
			targets, names, inherit := splitRequest(c)
			if len(targets) >= 2 {
				if _, err := h.repo.SplitByTargets(t, targets, names, inherit); err != nil {
					setFlashErrCookie(c, err.Error())
					return c.Redirect(http.StatusSeeOther, taskPagePath(id, true)+"?err=split")
				}
			} else {
				_ = h.repo.ReplaceTaskAssets(t.TaskID, formAssetIDs(c))
			}
		} else {
			_ = h.repo.ReplaceTaskAssets(t.TaskID, formAssetIDs(c))
		}
	}
	recordTaskNotice(h.notices, c, t, existing.Assignee)
	if err := h.saveOccurrenceStatus(existing, t, c); err != nil {
		code := "rec_rule"
		if strings.Contains(err.Error(), "제외 사유") {
			code = "rec_skip_reason"
		} else if strings.Contains(err.Error(), "다음 조치일") {
			code = "rec_defer_date"
		}
		return c.Redirect(http.StatusSeeOther, taskPagePath(id, registerScope)+"?err="+code)
	}
	if registerScope && !sel.Empty() {
		if err := h.saveSelectionOnTask(t.TaskID, sel); err != nil {
			return err
		}
	} else if !registerScope {
		if err := h.saveSupportMembers(c, t.TaskID, t.Assignee); err != nil {
			return err
		}
	}
	if err := h.repo.SyncGroupMemberTasks(t); err != nil { // 95-262 #3: 그룹 구성원별 업무 맞춤
		log.Printf("그룹 구성원 업무 맞춤 실패 %s: %v", t.TaskID, err)
	}
	if adminGTD && !registerScope {
		h.addActionSaveActivity(existing, t, c)
		h.ensureWaitingAction(t)
	}
	if existing.SourceType == model.WBSourceMaintenance && h.mntRepo != nil && existing.SourceID != "" {
		if v, err := h.mntRepo.GetVisit(existing.SourceID); err == nil && v != nil {
			v.ProjectID = projectID
			_ = h.mntRepo.UpdateVisit(*v)
		}
	}
	h.syncVisitDateFromTask(t.SourceType, t.SourceID, t.WorkDate)
	if registerScope && existing.SourceType == model.WBSourceMaintenance && strings.TrimSpace(existing.SourceID) != "" {
		clockChanged := model.ClockHHMM(t.StartTime) != model.ClockHHMM(existing.StartTime) ||
			model.ClockHHMM(t.EndTime) != model.ClockHHMM(existing.EndTime)
		if clockChanged && strings.TrimSpace(t.StartTime) != "" {
			_ = h.repo.PushEnvelopeToVisit(existing.SourceID, t.StartTime, t.EndTime, t.DurationMin)
		}
	}
	back := strings.TrimSpace(c.FormValue("back"))
	base := "/workboard/tasks/" + id
	if registerScope {
		base += "/edit"
	}
	loc := base + "?ok=saved"
	if back != "" {
		loc += "&back=" + url.QueryEscape(back)
	}
	return c.Redirect(http.StatusSeeOther, loc)
}

// ShowTask 조치 화면 — 등록 정보는 읽기 전용, 상태·완료만 다룬다 (§33.6)
func (h *WorkboardHandler) ShowTask(c echo.Context) error {
	return h.renderTaskPage(c, false)
}

// EditTask 등록·수정 화면 — 업무 구분·반복은 여기서만 바꾼다 (§33.6)
func (h *WorkboardHandler) EditTask(c echo.Context) error {
	t, err := h.repo.GetTask(c.Param("id"))
	if err != nil || t == nil {
		return echo.ErrNotFound
	}
	if handled, err := denyUnlessCanEditRegistration(c, t); err != nil || handled {
		return err
	}
	return h.renderTaskPage(c, true)
}

func (h *WorkboardHandler) renderTaskPage(c echo.Context, editMode bool) error {
	id := c.Param("id")
	today := time.Now().Format(dateLayout)
	t, err := h.repo.GetTask(id)
	if err != nil || t == nil {
		return echo.ErrNotFound
	}
	if err := denyOtherOrgTask(c, t); err != nil {
		return err
	}
	canWrite := canEditTask(c, t.Assignee, t.AssigneeUserID)
	children, _ := h.repo.ListChildren(id)
	for i := range children {
		children[i].OccurrenceStatus = model.OccurrenceStatusForDisplay(children[i], today)
	}
	if t.RecurrenceRole == model.RecurrenceRoleOccurrence {
		t.OccurrenceStatus = model.OccurrenceStatusForDisplay(*t, today)
	}
	subtasks, _ := h.repo.ListSubtasks(id)
	var sourceHref, sourceLabel string
	var asSource *model.ASReceipt
	var asClosed bool
	var completeLocal string
	tgt := h.taskActionTarget(c, t)
	actionHref, actionLabel, canAction := tgt.Href, tgt.Label, tgt.Can
	switch t.SourceType {
	case model.WBSourceAS:
		sourceHref = asOpenHref(t.SourceID)
		sourceLabel = t.SourceID
		if as, _ := h.asRepo.GetByID(repository.OrgAll, t.SourceID); as != nil {
			asSource = as
			if as.ASNumber != "" {
				sourceLabel = as.ASNumber
			}
			asClosed = isASClosedStatus(as.Status)
			if as.CompleteDatetime != nil && !as.CompleteDatetime.IsZero() {
				completeLocal = as.CompleteDatetime.Format("2006-01-02 15:04")
			}
		}
	case model.WBSourceMaintenance:
		if v, _ := h.mntRepo.GetVisit(t.SourceID); v != nil {
			sourceHref = mntVisitHref(*v)
			sourceLabel = mntVisitNumber(*v)
			if v.Completed {
				t.Status = model.WBTaskComplete
				if t.Progress < 100 {
					t.Progress = 100
				}
				_ = h.repo.SyncMaintenanceTaskStatus(t.SourceID, true)
			}
		} else {
			sourceHref = "/maintenance"
			sourceLabel = t.SourceID
		}
	case model.WBSourceSalesActivity:
		if sid := h.repo.SalesIDByActivity(t.SourceID); sid != "" {
			sourceHref = "/sales/" + sid
			sourceLabel = sid
		}
	}
	pwPartsN, pwAttN := 0, 0
	if t.WorkType == model.WBWorkProjectWork {
		_ = h.repo.LoadTaskActionFields(t)
		if parts, err := h.repo.ListWorkTaskParts(t.OrgID, t.TaskID); err == nil {
			pwPartsN = len(parts)
		}
		if h.attach != nil && h.attach.repo != nil {
			if atts, err := h.attach.repo.ListByRef(model.RefTypeWorkTask, t.TaskID); err == nil {
				pwAttN = len(atts)
			}
		}
		if strings.TrimSpace(t.CompleteDatetime) != "" {
			completeLocal = t.CompleteDatetime
		}
	}
	var parent *model.WorkTask
	if t.ParentTaskID != "" {
		parent, _ = h.repo.GetTask(t.ParentTaskID)
	}
	assignees := listAssignableForPicker(h.userRepo, c)
	workProjects, _ := h.repo.ListWorkPickProjects(taskOrgID(c, t))
	workProjects = ensureTaskProjectListed(t, workProjects)
	projects := workProjects
	workSites, _ := h.repo.ListTaskSites(t.TaskID)
	customers, _ := h.customerRepo.ListSelectable()
	supportMembers, _ := h.repo.ListMembers(t.TaskID)
	var supportOnly []model.WorkTaskMember
	for _, m := range supportMembers {
		if m.IsSupport() {
			supportOnly = append(supportOnly, m)
		}
	}
	pickerOwner, pickerIDs := pickerSeedFromTask(t, supportMembers, assignees)
	storedNames := storedPickerNamesFromTask(t, supportMembers)
	assignees = ensurePickerUsersNamed(h.userRepo, assignees, storedNames, append(pickerIDs, pickerOwner, currentUserID(c))...)
	planStart, planEnd, planSegN := planClockOf(h.repo, t)
	t.StartTime, t.EndTime = planStart, planEnd
	t.Assignee = userDisplayName(h.userRepo, t.AssigneeUserID, t.Assignee)
	var taskLeaveNames []string
	if h.mntRepo != nil {
		if lr := h.mntRepo.Leaves(); lr != nil && t.WorkDate != "" {
			if items, err := lr.ListInRange(t.WorkDate, t.WorkDate); err == nil {
				hit := map[string]bool{}
				for _, it := range items {
					n := strings.TrimSpace(it.UserName)
					if n != "" && !hit[n] {
						hit[n] = true
						taskLeaveNames = append(taskLeaveNames, n)
					}
				}
			}
		}
	}
	back := strings.TrimSpace(c.QueryParam("back"))
	if back == "" {
		back = workboardHomeURL("")
	}
	if canAction && strings.TrimSpace(actionHref) != "" {
		actionHref = hrefWithBack(actionHref, back)
	}
	active := NavWorkRegister
	if !editMode {
		active = workboardNavActive(back)
	}
	wgShow, wgShowJSON := h.workGroupPicks(c)
	data := map[string]interface{}{
		"Title":                t.Title,
		"Active":               active,
		"EditMode":             editMode,
		"Task":                 t,
		"Children":             children,
		"Parent":               parent,
		"SourceHref":           sourceHref,
		"SourceLabel":          sourceLabel,
		"ActionHref":           actionHref,
		"ActionLabel":          actionLabel,
		"CanAction":            canAction,
		"ASClosed":             asClosed,
		"ASSource":             asSource,
		"CompleteLocal":        completeLocal,
		"Assignees":            assignees,
		"AssigneeRequired":     requiresAssigneeChoice(c),
		"PickerNames":          overlayPickerStoredNames(h.userRepo, pickerNamesFor(h.userRepo, assignees, append(pickerIDs, pickerOwner, currentUserID(c))...), storedNames),
		"PickerOwnerID":        pickerOwner,
		"PickerUserIDs":        pickerIDs,
		"DisplayAssignee":      userDisplayName(h.userRepo, t.AssigneeUserID, t.Assignee),
		"PlanSegCount":         planSegN,
		"PlanSegReadOnly":      planSegN >= 2,
		"SupportMembers":       supportOnly,
		"WorkGroups":           wgShow,
		"WorkGroupsJSON":       wgShowJSON,
		"DayLeaveNames":        taskLeaveNames,
		"Projects":             projects,
		"WorkProjects":         workProjects,
		"WorkSites":            workSites,
		"SiteCheckDays":        model.DatesInclusive(t.WorkDate, t.DueDate),
		"SiteCheckRate":        siteCheckRateOf(h.repo, t, workSites),
		"SiteCheckHit":         siteCheckHitOf(h.repo, t.TaskID),
		"CanCheckSites":        canCheckTaskSiteProgress(c, t),
		"TrackProgress":        h.repo.TrackProgress(t.TaskID),
		"Customers":            customers,
		"CanWrite":             canWrite,
		"CanDelete":            false,
		"DeleteDisabledReason": "",
		"CanPlanEdit":          canPlanEditTask(c, t),
		"CanCarry":             canPlanEditTask(c, t),
		"CanEditRegistration":  canEditRegistrationTask(c, t),
		"RegistrationLockMsg":  registrationLockNotice(c, t, canWrite),
		"TaskDelayed":          model.TaskDelayState(*t, today).Delayed,
		"TaskDelayDays":        model.TaskDelayState(*t, today).Days,
		"FlashOK":              c.QueryParam("ok"),
		"FlashErr":             c.QueryParam("err"),
		"FlashErrMsg":          firstNonEmpty(visibleQueryErr(c.QueryParam("err")), gtdFlashMsg(c.QueryParam("err"), c.QueryParam("n"))),
		"Notice":               c.QueryParam("notice"),
		"Today":                time.Now().Format(dateLayout),
		"BackURL":              back,
		"BackLabel":            workboardBackLabel(back),
		"CalendarURL":          workboardCalendarURL(t.WorkDate, t.DueDate),
		"Subtasks":             subtasks,
		"CanAddSubtask":        canWrite && t.SourceType == "" && t.RecurrenceRole != model.RecurrenceRoleOccurrence && h.repo.CanAttachSubtask(t.TaskID) == nil,
		"PWPartsCount":         pwPartsN,
		"PWAttachCount":        pwAttN,
		"PWStatusLabel":        model.WorkTaskActionStatusLabel(t.Status, t.ResultCode),
	}
	mergeCarryModal(data)
	delKey, delWhy := deleteKeyForTask(*t)
	if delKey == "" {
		data["CanDelete"] = false
		data["DeleteDisabledReason"] = delWhy
	} else if block := h.listDeleteBlockReason(c, t); block != "" {
		data["CanDelete"] = false
		data["DeleteDisabledReason"] = block
	} else {
		data["CanDelete"] = true
		data["DeleteDisabledReason"] = ""
	}
	if hist, err := h.repo.ListDelaysByTask(t.TaskID); err == nil {
		data["DelayHistory"] = hist
	}
	if latest, err := h.repo.LatestDelayReasons([]string{t.TaskID}); err == nil {
		data["DelayReason"] = latest[t.TaskID]
		data["DelayReasonShort"] = model.TruncRunes(latest[t.TaskID], 40)
	}
	if items, err := h.repo.ListItems(t.TaskID); err == nil {
		data["WorkItems"] = items
	}
	attachWorkItemView(data, h, t, !canWrite)
	attachWorkSegData(data, h.repo, t, c.QueryParam("err"), "/workboard/tasks/"+t.TaskID, !canWrite)
	attachLiveWorkData(data, h, c, t)
	sel := map[string]bool{}
	for _, a := range t.LinkedAssets {
		sel[a.AssetID] = true
	}
	data["SelectedAssetIDs"] = sel
	data["CustomerAssets"] = []model.Asset{}
	if t.CustomerID != "" {
		assets, _ := h.repo.ListCustomerAssets(t.CustomerID)
		data["CustomerAssets"] = assets
	}
	if t.SourceType == model.WBSourceMaintenance && h.mntRepo != nil && strings.TrimSpace(t.SourceID) != "" {
		if items, err := h.mntRepo.ListVisitTargets(t.SourceID); err == nil {
			data["MntEquipmentLine"] = model.FormatVisitTargetsLine(items)
		}
	}
	if t.SourceType == "" && h.asRepo != nil {
		if src, _ := h.asRepo.GetByMovedTaskID(t.TaskID); src != nil {
			data["MovedFromAS"] = src
		}
	}
	rule := defaultRecurrenceForm(t, data["Today"].(string))
	archived := false
	if saved, _ := h.repo.GetRecurrence(t.TaskID); saved != nil {
		rule = *saved
		archived = saved.Archived
	}
	if form, ok := c.Get("recurrence_form").(*model.WorkRecurrence); ok && form != nil {
		rule = *form
		rule.Archived = archived
	}
	var preview *model.OccurrencePreview
	if p, ok := c.Get("recurrence_preview").(*model.OccurrencePreview); ok {
		preview = p
	}
	occN, _ := h.repo.CountOccurrences(t.TaskID)
	holidayBanners := []string{}
	if preview != nil {
		holidayBanners = preview.HolidayBanners
	} else {
		missing := h.holidayYearMissing()
		for _, y := range recurrenceYears(rule.StartDate, rule.EndDate) {
			if missing(y) {
				holidayBanners = append(holidayBanners, model.HolidayMissingBanner(y))
			}
		}
	}
	data["Recurrence"] = rule
	data["WeekdayOn"] = model.ParseWeekdays(rule.Weekdays)
	data["RecurrencePreview"] = preview
	data["OccurrenceCount"] = occN
	data["RecurrenceArchived"] = archived
	completeOcc, _ := h.repo.CountCompleteOccurrences(t.TaskID)
	data["CompleteOccurrenceCount"] = completeOcc
	changeMode := model.RecurrenceChangeFuture
	if m, ok := c.Get("recurrence_change_mode").(string); ok && m != "" {
		changeMode = model.NormalizeRecurrenceChangeMode(m)
	}
	data["ChangeMode"] = changeMode
	if preview != nil && occN > 0 {
		model.AnnotateOccurrenceChange(preview, children, changeMode, today)
	}
	data["HolidayBanners"] = holidayBanners
	data["FlashN"] = c.QueryParam("n")
	data["FlashReport"] = c.QueryParam("report")
	prog := model.CalcOccurrenceProgress(children, rule.ProgressIncludeFuture, today)
	data["OccProgress"] = prog
	data["OpenOccurrenceCount"] = prog.Open
	data["IsOccurrence"] = t.RecurrenceRole == model.RecurrenceRoleOccurrence
	data["FlashKeep"] = c.QueryParam("keep")
	h.attachOccCloseAll(c, data, t, rule.Archived, prog.Open)
	data["NeedFinalResult"] = occN > 0 &&
		model.NormalizeCompletePolicy(rule.CompletePolicy) == model.CompletePolicyRequireResult &&
		prog.Open == 0 && strings.TrimSpace(rule.FinalResult) == "" &&
		t.Status != model.WBTaskComplete
	nextOcc := ""
	for _, ch := range children {
		if ch.RecurrenceRole != model.RecurrenceRoleOccurrence || !model.OccurrenceOpen(ch) {
			continue
		}
		d := strings.TrimSpace(ch.WorkDate)
		if d == "" {
			d = strings.TrimSpace(ch.DueDate)
		}
		if d >= today {
			nextOcc = d
			break
		}
		if nextOcc == "" {
			nextOcc = d
		}
	}
	data["NextOccurrence"] = nextOcc
	data["RecurrenceCycle"] = model.RecurrenceCycleLabel(rule)
	dueForDn := strings.TrimSpace(t.DueDate)
	if dueForDn == "" {
		dueForDn = strings.TrimSpace(rule.EndDate)
	}
	if days, ok := model.DaysUntil(dueForDn, today); ok && t.ParentTaskID == "" && occN > 0 {
		data["DueTone"] = model.DueUrgency(days, true)
		if days >= 0 {
			data["DueLabel"] = fmt.Sprintf("D-%d", days)
		} else {
			data["DueLabel"] = fmt.Sprintf("D+%d", -days)
		}
	}
	if t.SourceType == "" && h.salesRepo != nil && canWrite && canWriteSales(c) {
		salesList, _ := h.salesRepo.List("", model.SalesStatusActive, "")
		data["CanConvertSales"] = true
		data["ConvertSalesHref"] = convertSalesHref(t.TaskID, salesList)
	}
	embed := c.QueryParam("embed") == "1"
	if embed {
		data["Embed"] = true
		data["HideNav"] = true
		data["CanWrite"] = false
	}
	h.renderTaskGTD(c, data, t)
	ak := h.repo.TaskActivityKind(t.TaskID)
	data["TaskActivityKind"] = ak
	data["ActivityLabel"] = model.WeeklyActivityLabel(ak)
	attachPlanLink(data, h.repo, t.ProjectID, t.TaskID)
	attachSiteBadges(data, h.repo, t.ProjectID)
	pending := t.WorkType == model.WBWorkSupport
	attachProjectPicker(c, h, data, projectPickerOptsForTask(t, workSites, editMode, pending))
	// 95-227: 「사업 매칭」 칸은 사업 목록이 바로 보이게 「나중에 매칭」을 끈 상태로 시작한다(켜 두면 목록이 숨겨진다).
	matchOpts := projectPickerOptsForTask(t, workSites, editMode, pending)
	matchOpts.Pending = false
	matchOpts.Selected, matchOpts.SelectedName = "", ""
	data["ProjectPickerMatch"] = buildProjectPicker(c, h, matchOpts)
	data["ProjectPickerClosed"] = buildProjectPicker(c, h, ProjectPickerOpts{
		IncludeClosed: true, AllowPending: true, Selected: t.ProjectID, SelectedName: t.ProjectName,
	})
	h.fillPlanProgress(c, data, t)
	return c.Render(http.StatusOK, "workboard/task_show.html", data)
}

// CreateSubtasks 행정/지원 업무에 일자별 하위업무 추가
func (h *WorkboardHandler) CreateSubtasks(c echo.Context) error {
	parent, err := h.repo.GetTask(c.Param("id"))
	if err != nil || parent == nil {
		return echo.ErrNotFound
	}
	if err := denyUnlessCanEditTask(c, parent); err != nil {
		return err
	}
	if parent.SourceType != "" {
		return c.Redirect(http.StatusSeeOther, "/workboard/tasks/"+parent.TaskID+"?err=sub")
	}
	dates, err := collectDatesFromForm(
		c.FormValue("sub_mode"), c.FormValue("daily_from"), c.FormValue("daily_to"), c.FormValue("sub_dates"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, "/workboard/tasks/"+parent.TaskID+"?err=sub")
	}
	if err := h.rejectIfOverlapDates(c, dates, parent.StartTime, parent.EndTime, parent.TaskID, occupancyNames(parent.Assignee, nil)); err != nil {
		return overlapDone(err)
	}
	dates = filterSkippedDates(dates, overlapSkipDateSet(c))
	n, err := h.repo.CreateSubtasks(parent, dates)
	if err != nil {
		if q := subtaskErrQuery(err); q != "" {
			return c.Redirect(http.StatusSeeOther, "/workboard/tasks/"+parent.TaskID+"?err="+q)
		}
		return err
	}
	return c.Redirect(http.StatusSeeOther,
		fmt.Sprintf("/workboard/tasks/%s?ok=sub&n=%d", parent.TaskID, n))
}

func (h *WorkboardHandler) saveAdminTaskSites(c echo.Context, t *model.WorkTask, siteIDs []string) error {
	if h == nil || h.repo == nil || t == nil {
		return nil
	}
	if t.WorkType == model.WBWorkSales {
		return nil
	}
	if err := h.repo.AssertCustomersActive(siteIDs); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	if err := h.repo.ReplaceTaskCustomers(t.TaskID, t.ProjectID, siteIDs); err != nil {
		return err
	}
	if t.CustomerID == "" {
		for _, id := range siteIDs {
			if s := strings.TrimSpace(id); s != "" {
				t.CustomerID = s
				_ = h.repo.UpdateTask(t)
				break
			}
		}
	}
	return nil
}

func applyCustomerForm(t *model.WorkTask, c echo.Context) {
	if t == nil {
		return
	}
	t.CustomerID = strings.TrimSpace(c.FormValue("customer_id"))
	t.CustomerName = strings.TrimSpace(c.FormValue("customer_name"))
	if t.CustomerID != "" {
		t.CustomerName = ""
	}
}

func (h *WorkboardHandler) applyTrackProgressFromForm(c echo.Context, t *model.WorkTask) {
	if h == nil || h.repo == nil || t == nil {
		return
	}
	if !model.TaskTracksSiteProgress(t.WorkType, t.SourceType) {
		return
	}
	days := model.DatesInclusive(t.WorkDate, t.DueDate)
	if len(days) < 2 {
		return
	}
	_ = c.Request().ParseForm()
	vals := c.Request().Form["track_progress"]
	if len(vals) == 0 {
		return
	}
	_ = h.repo.SetTrackProgress(t.TaskID, strings.TrimSpace(vals[len(vals)-1]) == "1")
}

func (h *WorkboardHandler) fillPlanProgress(c echo.Context, data map[string]interface{}, t *model.WorkTask) {
	if data == nil || t == nil || h == nil || h.repo == nil {
		return
	}
	view := h.repo.PlanProgressView(t.TaskID)
	data["PlanChip"] = view.Chip
	data["PlanAllDone"] = view.AllDone
	data["PlanID"] = view.PlanID
	data["PlanDone"] = view.Done
	data["PlanTotal"] = view.Total
	data["OffPlan"] = h.repo.SitesOffPlan(t.TaskID)
	data["CanConfirmPlan"] = mayConfirmPlan(c, t.ProjectID, h.repo)
	td, tt, _ := h.repo.TaskSiteCheckRate(t.TaskID, t.WorkDate, t.DueDate, nil)
	data["TaskSiteDone"] = td
	data["TaskSiteTotal"] = tt
	h.fillProgressPanel(c, data, t) // 95-226 진행률·일자별·부하량·연기 패널
}

func mayConfirmPlan(c echo.Context, projectID string, repo *repository.WBRepo) bool {
	if isReadOnly(c) || viewAsActive(c) || currentRole(c) == model.RoleObserver || currentRole(c) == model.RoleCLevel {
		return false
	}
	if model.IsAdminGrade(currentRole(c)) {
		return true
	}
	if repo == nil {
		return false
	}
	return repo.HasExecutionDuty(projectID, currentUserID(c))
}

func siteCheckRateOf(repo *repository.WBRepo, t *model.WorkTask, sites []repository.WorkTaskSite) string {
	if t != nil && repo != nil {
		if view := repo.PlanProgressView(t.TaskID); view.PlanID != "" {
			return model.SiteCheckRateLabel(view.Done, view.Total)
		}
	}
	if repo == nil || t == nil {
		return "—"
	}
	_, _, lab := repo.TaskSiteCheckRate(t.TaskID, t.WorkDate, t.DueDate, sites)
	return lab
}

func siteCheckHitOf(repo *repository.WBRepo, taskID string) map[string]string {
	out := map[string]string{}
	if repo == nil {
		return out
	}
	rows, err := repo.ListSiteChecks(taskID)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.CustomerID+"|"+r.WorkDate] = r.Status
	}
	return out
}

func canWriteWorkboard(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	return hasPerm(c, model.PermWorkboard)
}

func taskPagePath(id string, register bool) string {
	p := "/workboard/tasks/" + id
	if register {
		p += "/edit"
	}
	return p
}

func convertSalesHref(taskID string, projects []model.SalesProject) string {
	q := "from_task=" + url.QueryEscape(taskID)
	if len(projects) == 1 {
		return "/sales/" + projects[0].SalesID + "?tab=timeline&" + q
	}
	return "/sales?" + q
}

func workboardRedirectPathOK(path string) bool {
	switch path {
	case "/workboard/register", "/workboard/kanban", "/workboard/tasks", "/workboard/board":
		return true
	}
	return strings.HasPrefix(path, "/workboard/tasks/")
}

func safeWorkboardRedirect(raw, fallback string) string {
	if fallback == "" {
		fallback = "/workboard/kanban"
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if strings.ContainsAny(raw, "\r\n\t") || strings.Contains(raw, "://") || strings.HasPrefix(raw, "//") {
		return fallback
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") {
		return fallback
	}
	if strings.Contains(u.Path, "..") {
		return fallback
	}
	if !workboardRedirectPathOK(u.Path) {
		return fallback
	}
	if u.RawQuery != "" {
		return u.Path + "?" + u.RawQuery
	}
	return u.Path
}

func rejectScheduleIfClosed(c echo.Context, t *model.WorkTask) error {
	if t == nil {
		return nil
	}
	st := strings.TrimSpace(t.Status)
	if st == model.WBTaskComplete || st == model.WBTaskCancelled {
		if err := c.Redirect(http.StatusSeeOther, redirectBack(c, "err=done")); err != nil {
			return err
		}
		return errScheduleClosed
	}
	return nil
}

func redirectBack(c echo.Context, q string) string {
	back := safeWorkboardRedirect(c.FormValue("redirect"), "/workboard/kanban")
	if q != "" {
		if strings.Contains(back, "?") {
			return back + "&" + q
		}
		return back + "?" + q
	}
	return back
}

func fmtScanInt(s string, out *int) {
	var n int
	for _, ch := range s {
		if ch >= '0' && ch <= '9' {
			n = n*10 + int(ch-'0')
		}
	}
	*out = n
}

// fillCategoryMarks 95-224: 목록 업무에 업무 구분 이름을 채우고, 사업도 구분도 없는 업무에 「분류 필요」를 붙인다.
// 원본(접수·점검·영업활동)에서 생긴 업무도 원본에서 사업을 받지 못했고 구분도 없으면 대상이다(매칭 규칙이 없는 건을 남겨 두는 용도).
// 자동 추정은 하지 않는다. 사업명 매칭 보류 업무는 별도 표시가 있어 제외한다.
func (h *WorkboardHandler) fillCategoryMarks(tasks []model.WorkTask) {
	if h == nil || h.repo == nil || len(tasks) == 0 {
		return
	}
	ids := make([]string, 0, len(tasks))
	for _, t := range tasks {
		if strings.TrimSpace(t.TaskID) != "" {
			ids = append(ids, t.TaskID)
		}
	}
	kinds := h.repo.TaskActivityKinds(ids)
	for i := range tasks {
		k := kinds[tasks[i].TaskID]
		tasks[i].ActivityLabel = model.WeeklyActivityLabel(k)
		if k == "" && strings.TrimSpace(tasks[i].ProjectID) == "" && !tasks[i].ProjectMatchPending {
			tasks[i].NeedCategory = true
		}
	}
}

// scheduleChangedForOverlap 저장 전후로 날짜·시각·점유 담당자가 달라졌는지. 95-262 #9
func scheduleChangedForOverlap(before, after *model.WorkTask, afterNames, beforeNames []string) bool {
	if before == nil || after == nil {
		return true
	}
	if strings.TrimSpace(before.WorkDate) != strings.TrimSpace(after.WorkDate) ||
		strings.TrimSpace(before.StartTime) != strings.TrimSpace(after.StartTime) ||
		strings.TrimSpace(before.EndTime) != strings.TrimSpace(after.EndTime) {
		return true
	}
	seen := map[string]bool{}
	for _, n := range beforeNames {
		if n = strings.TrimSpace(n); n != "" {
			seen[n] = true
		}
	}
	for _, n := range afterNames {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			return true
		}
	}
	return false
}
