package handler

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
)

type boardEntries struct {
	Placed         []boardItem
	Unplaced       []boardItem
	Overdue        []boardItem
	Exec           []boardItem
	PlanN          int
	ActN           int
	OtherUnplacedN int
}

func (e boardEntries) keySet() map[string]bool {
	out := map[string]bool{}
	for _, it := range e.Placed {
		out[it.DedupKey] = true
	}
	for _, it := range e.Unplaced {
		out[it.DedupKey] = true
	}
	for _, it := range e.Overdue {
		out[it.DedupKey] = true
	}
	return out
}

func boardKeepQuery(c echo.Context) url.Values {
	v := url.Values{}
	if m := strings.TrimSpace(c.QueryParam("mine")); m != "" {
		v.Set("mine", m)
	}
	if s := strings.TrimSpace(c.QueryParam("show")); s != "" {
		plan, act := model.ParseScheduleShow(s)
		v.Set("show", model.EncodeScheduleShow(plan, act))
	}
	if a := normalizeAssigneeFilter(c.QueryParam("assignee")); a != "" {
		v.Set("assignee", a)
	}
	for _, id := range splitMemberIDs(c.QueryParams()["members"]) {
		v.Add("members", id)
	}
	if q := strings.TrimSpace(c.QueryParam("q")); q != "" {
		v.Set("q", q)
	}
	if auto := strings.TrimSpace(c.QueryParam("auto")); auto != "" {
		v.Set("auto", auto)
	}
	if p := strings.TrimSpace(c.QueryParam("project")); p != "" {
		v.Set("project", p)
	}
	if g := strings.TrimSpace(c.QueryParam("work_group_id")); g != "" {
		v.Set("work_group_id", g)
	}
	if parseBoardCols(c.QueryParam("cols")) == boardColsFlat {
		v.Set("cols", boardColsFlat)
	}
	_, p := parseBoardDisplay(c.QueryParam("view"), c.QueryParam("range"))
	if p == boardRangeWeek || p == boardRangeMonth {
		v.Set("range", p)
	}
	return v
}

func boardURL(view, date string, keep url.Values) string {
	u := "/workboard/board?view=" + url.QueryEscape(view) + "&date=" + url.QueryEscape(date)
	if enc := keep.Encode(); enc != "" {
		u += "&" + enc
	}
	return u
}

// asSplitRoleSuffix 같은 원본(AS·그룹 업무)에서 갈라진 업무를 서로 다른 카드로 센다.
// asset: = 자산별 분리 업무, member: = 업무 그룹 구성원별 업무(95-262 #3·AS 그룹).
// member: 를 빼면 그룹 구성원의 카드가 대표자 카드와 같은 키가 되어 일정표에서 한 사람만 보인다(95-291).
func asSplitRoleSuffix(role string) string {
	role = strings.TrimSpace(role)
	if strings.HasPrefix(role, "asset:") || strings.HasPrefix(role, "member:") {
		return "|" + role
	}
	return ""
}

func taskDedupKey(t model.WorkTask) string {
	if st, id := strings.TrimSpace(t.SourceType), strings.TrimSpace(t.SourceID); st != "" && id != "" {
		return st + ":" + id + asSplitRoleSuffix(t.SourceRole)
	}
	if id := strings.TrimSpace(t.TaskID); id != "" {
		return "task:" + id
	}
	return "task:" + t.Title
}

func cardDedupKey(card model.WBCard) string {
	if card.Kind == "wi" || card.Category == model.WorkPrefixConfirm || card.Category == model.WorkPrefixSupport {
		cat := strings.TrimSpace(card.Category)
		if cat == "" {
			cat = "wi"
		}
		return cat + ":" + strings.TrimSpace(card.RefID)
	}
	if asID := cardASDedupID(card); asID != "" {
		return model.WBSourceAS + ":" + asID + asSplitRoleSuffix(card.SourceRole)
	}
	if card.Kind == "task" || strings.TrimSpace(card.TaskID) != "" {
		id := strings.TrimSpace(card.TaskID)
		if id == "" {
			id = strings.TrimSpace(card.RefID)
		}
		return "task:" + id
	}
	kind := strings.TrimSpace(card.Kind)
	if kind == "" {
		kind = strings.TrimSpace(card.Category)
	}
	return kind + ":" + strings.TrimSpace(card.RefID)
}

// cardASDedupID 접수 팔레트(as:<ASID>)와 날짜 없는 일일업무 카드를 같은 AS 로 묶는다.
func cardASDedupID(card model.WBCard) string {
	if card.Kind == model.WBSourceAS {
		return strings.TrimSpace(card.RefID)
	}
	if card.Category != model.WBSourceAS {
		return ""
	}
	if href := strings.TrimSpace(card.SourceHref); href != "" {
		if id := asIDFromActionHref(href); id != "" {
			return id
		}
	}
	if sid := strings.TrimSpace(card.SourceNumber); sid != "" && !strings.HasPrefix(sid, "R") {
		return sid
	}
	return ""
}

func asIDFromActionHref(href string) string {
	href = strings.TrimSpace(href)
	const p = "/as/"
	i := strings.Index(href, p)
	if i < 0 {
		return ""
	}
	rest := href[i+len(p):]
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		rest = rest[:j]
	}
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		rest = rest[:q]
	}
	return strings.TrimSpace(rest)
}

func formatMonthDay(ymd string) string {
	t, err := time.ParseInLocation(dateLayout, ymd, time.Local)
	if err != nil {
		return ymd
	}
	return fmt.Sprintf("%02d. %02d", int(t.Month()), t.Day())
}

func cardDueTag(planned, today string) (tag string, late bool) {
	planned = strings.TrimSpace(planned)
	if planned == "" {
		return "날짜 미정", false
	}
	if today != "" && planned < today {
		return "예정일 경과 " + formatMonthDay(planned), true
	}
	return "예정일 " + formatMonthDay(planned), false
}

func (h *WorkboardHandler) collectBoardEntries(c echo.Context, from, to string, scope boardScope) (boardEntries, error) {
	return h.collectBoardEntriesAuto(c, from, to, scope, c.QueryParam("auto") != "0")
}

func (h *WorkboardHandler) collectBoardEntriesAuto(c echo.Context, from, to string, scope boardScope, doAuto bool) (boardEntries, error) {
	var out boardEntries
	scope = h.withBoardMemberFilter(c, scope)
	org := currentOrg(c)
	today := time.Now().Format(dateLayout)
	projectFilter := h.sanitizeProjectQuery(c)
	groupFilter := strings.TrimSpace(c.QueryParam("work_group_id"))

	syncFrom, syncTo := registerSyncWindow(from, to)
	h.syncMaintenanceTasks(syncFrom, syncTo, org)

	if doAuto {
		autoFrom := from
		if registerPastDayLockEnabled && autoFrom < today {
			autoFrom = today
		}
		if autoFrom <= to {
			if _, err := h.autoPlacePlanned(autoFrom, to, org); err != nil {
				return out, err
			}
		}
	}

	placed, err := h.repo.ListTasksBetweenForOrg(from, to, org)
	if err != nil {
		return out, err
	}
	placed = ensureTimelineDisplayTimes(placed)
	var asWorkUnconf map[string]bool
	placed, asWorkUnconf = h.prepareCalendarTasks(placed)

	asIDs, mntIDs := collectASMntIDs(placed)
	asStatus, _ := h.repo.ASStatusesByIDs(asIDs)
	mntDone, _ := h.repo.MaintenanceCompletedByIDs(mntIDs)
	var visible []model.WorkTask
	for _, t := range placed {
		ok := false
		t, ok = applyWorkboardSourceStatus(t, asStatus, mntDone)
		if !ok || t.Status == model.WBTaskCancelled {
			continue
		}
		visible = append(visible, t)
	}
	visible = filterTasksByProject(visible, projectFilter)
	visible = filterTasksByWorkGroup(visible, groupFilter)

	ids := taskIDsOf(visible)
	memberMap := map[string][]model.WorkTaskMember{}
	if len(ids) > 0 {
		if m, err := h.repo.ListMembersByTaskIDs(ids); err == nil {
			memberMap = m
		}
	}
	allVisible := visible
	visible = applyBoardPeopleFilter(visible, memberMap, scope)
	visible = applyViewGroupToTasks(c, allVisible, visible, scope)

	siteLines := map[string]string{}
	ids = taskIDsOf(visible)
	if len(ids) > 0 {
		if m, err := h.repo.TaskSiteLinesByTaskIDs(ids); err == nil {
			siteLines = m
		}
	}
	var custIDs []string
	for i := range visible {
		if line := siteLines[visible[i].TaskID]; line != "" {
			visible[i].SiteLine = line
		}
		if cid := strings.TrimSpace(visible[i].CustomerID); cid != "" {
			custIDs = append(custIDs, cid)
		}
	}
	addrMap := map[string]string{}
	if h.customerRepo != nil && len(custIDs) > 0 {
		if m, err := h.customerRepo.AddressesByIDs(custIDs); err == nil {
			addrMap = m
		}
	}

	seen := map[string]bool{}
	write := boardCanWrite(c)
	for _, t := range visible {
		it := buildBoardItem(h.userRepo, t, memberMap[t.TaskID], addrMap[strings.TrimSpace(t.CustomerID)], today)
		it.Members = memberMap[t.TaskID]
		it.DedupKey = taskDedupKey(t)
		it.Href = t.DetailHref()
		if t.SourceType == model.WBSourceASWork && asWorkUnconf[t.SourceID] && strings.TrimSpace(t.WorkDate) != "" {
			it.Tentative = true
		}
		if ds := model.TaskDelayState(t, today); ds.Delayed {
			it.Overdue = true
			it.OverdueDays = ds.Days
		}
		if seen[it.DedupKey] {
			continue
		}
		seen[it.DedupKey] = true
		out.Placed = append(out.Placed, it)
	}
	out.PlanN = len(out.Placed)

	execRaw, procDates, err := h.repo.ListTasksWithProcessBetweenForOrg(from, to, org)
	if err != nil {
		return out, err
	}
	execRaw = ensureTimelineDisplayTimes(execRaw)
	asIDs2, mntIDs2 := collectASMntIDs(execRaw)
	asStatus2, _ := h.repo.ASStatusesByIDs(asIDs2)
	mntDone2, _ := h.repo.MaintenanceCompletedByIDs(mntIDs2)
	var execVis []model.WorkTask
	for _, t := range execRaw {
		ok := false
		t, ok = applyWorkboardSourceStatus(t, asStatus2, mntDone2)
		if !ok || t.Status == model.WBTaskCancelled {
			continue
		}
		execVis = append(execVis, t)
	}
	execVis = filterTasksByProject(execVis, projectFilter)
	execVis = filterTasksByWorkGroup(execVis, groupFilter)
	execIDs := taskIDsOf(execVis)
	execMem := map[string][]model.WorkTaskMember{}
	if len(execIDs) > 0 {
		if m, err := h.repo.ListMembersByTaskIDs(execIDs); err == nil {
			execMem = m
		}
	}
	allExec := execVis
	execVis = applyBoardPeopleFilter(execVis, execMem, scope)
	execVis = applyViewGroupToTasks(c, allExec, execVis, scope)
	execSeen := map[string]bool{}
	for _, t := range execVis {
		days := procDates[t.TaskID]
		if len(days) == 0 {
			continue
		}
		for _, day := range days {
			it := buildBoardItem(h.userRepo, t, execMem[t.TaskID], addrMap[strings.TrimSpace(t.CustomerID)], today)
			it.Members = execMem[t.TaskID]
			it.DedupKey = taskDedupKey(t) + "|act|" + day
			it.Href = t.DetailHref()
			it.PlaceDate = day
			k := it.DedupKey
			if execSeen[k] {
				continue
			}
			execSeen[k] = true
			out.Exec = append(out.Exec, it)
		}
	}
	out.ActN = len(out.Exec)

	asCards, mntCards, adminCards, salesCards, unassignedCards, err := h.registerPalette(org, strings.TrimSpace(c.QueryParam("palette")) == "all")
	if err != nil {
		return out, err
	}
	workCards, err := h.paletteWorkCards(org)
	if err != nil {
		return out, err
	}
	allCards := []model.WBCard{}
	allCards = append(allCards, asCards...)
	allCards = append(allCards, mntCards...)
	allCards = append(allCards, adminCards...)
	allCards = append(allCards, salesCards...)
	allCards = append(allCards, workCards...)
	allCards = append(allCards, unassignedCards...)
	allCards = filterCardsByProject(allCards, projectFilter)

	undatedTasks, err := h.repo.ListUndatedASTasksForOrg(org)
	if err != nil {
		return out, err
	}
	undatedCards := undatedASCards(undatedTasks)
	if undatedWork, uErr := h.repo.ListUndatedASWorkTasksForOrg(org); uErr == nil {
		undatedCards = append(undatedCards, undatedASWorkCards(undatedWork)...)
	}

	var rawUnplaced []model.WBCard
	rawUnplaced = append(rawUnplaced, allCards...)
	rawUnplaced = append(rawUnplaced, undatedCards...)

	var filtered []model.WBCard
	if scope.MembersRequested {
		filtered = filterCardsByMemberNames(rawUnplaced, scope.memberNames())
	} else {
		filtered = filterCardsByAssignee(rawUnplaced, scope.AssigneeFilter)
	}
	out.OtherUnplacedN = unplacedOtherCount(rawUnplaced, filtered)

	for _, card := range filtered {
		if card.Dimmed {
			continue
		}
		key := cardDedupKey(card)
		if key == ":" || seen[key] {
			continue
		}
		it := cardToUnplacedItem(c, card, today, write, scope)
		it.DedupKey = key
		seen[key] = true
		out.Unplaced = append(out.Unplaced, it)
	}

	overdue, err := h.boardOverdueItems(c, from, org, scope, today, write, seen)
	if err != nil {
		return out, err
	}
	out.Overdue = overdue
	return out, nil
}

func unplacedOtherCount(all, mine []model.WBCard) int {
	if len(all) <= len(mine) {
		return 0
	}
	hit := map[string]bool{}
	for _, c := range mine {
		hit[cardDedupKey(c)] = true
	}
	n := 0
	for _, c := range all {
		if c.Dimmed {
			continue
		}
		k := cardDedupKey(c)
		if !hit[k] {
			n++
			hit[k] = true
		}
	}
	return n
}

func cardToUnplacedItem(c echo.Context, card model.WBCard, today string, write bool, scope boardScope) boardItem {
	t := model.WBCardAsWaitingTask(card)
	it := buildBoardItem(nil, t, nil, "", today)
	it.Unplaced = true
	it.DateLabel = "날짜 미정"
	href := strings.TrimSpace(card.SourceHref)
	if href == "" {
		href = card.DetailHref()
	}
	if href == "" {
		href = t.DetailHref()
	}
	it.Href = href
	it.PlaceKind = card.Kind
	it.PlaceRef = card.RefID
	it.PlaceAssignee = strings.TrimSpace(card.Assignee)
	it.PlaceDur = card.DurationMin
	if it.PlaceDur <= 0 {
		it.PlaceDur = 30
	}
	it.PlaceDue = strings.TrimSpace(card.PlannedDay)
	it.DueTag, it.DueLate = cardDueTag(it.PlaceDue, today)
	it.CustomerLine = strings.TrimSpace(card.SubTitle)
	if it.CustomerLine == "" {
		it.CustomerLine = strings.TrimSpace(t.OrgName)
	}
	it.CanPlace = write && canPlaceCard(c, card)
	if !scope.ScopeAll {
		it.AssigneeName = ""
		it.AssigneeExtra = ""
	}
	return it
}

func canPlaceCard(c echo.Context, card model.WBCard) bool {
	if strings.TrimSpace(card.Assignee) == "" {
		return isAdminRole(c) || isOfficeRole(c)
	}
	return canEditTask(c, card.Assignee, "")
}

func (h *WorkboardHandler) boardOverdueItems(c echo.Context, from, org string, scope boardScope, today string, write bool, seen map[string]bool) ([]boardItem, error) {
	if h.workBoard == nil {
		return nil, nil
	}
	var mineKeys []string
	if scope.MembersRequested {
		mineKeys = scope.memberNames()
		if len(mineKeys) == 0 {
			return nil, nil
		}
	} else if strings.TrimSpace(scope.AssigneeFilter) != "" {
		mineKeys = []string{scope.AssigneeFilter}
	}
	delayed, err := h.workBoard.ListBucketOnForOrg(model.WorkBucketDelayed, from, "", mineKeys, 0, org)
	if err != nil {
		return nil, err
	}
	stampWorkListOverdue(delayed, today)
	var merged []model.WorkListItem
	uSeen := map[string]bool{}
	for _, it := range delayed {
		if !model.WorkListTaskDelayState(it, today).Delayed {
			continue
		}
		k := model.WorkListItemKey(it)
		if uSeen[k] {
			continue
		}
		uSeen[k] = true
		merged = append(merged, it)
	}
	var out []boardItem
	for _, it := range merged {
		k := model.WorkListItemKey(it)
		if seen[k] {
			continue
		}
		if it.MappedStatus == model.WBTaskComplete || it.Status == model.WBTaskComplete {
			continue
		}
		bi := workListToBoardItem(it, today)
		bi.Overdue = true
		if bi.OverdueDays < 1 {
			bi.OverdueDays = 1
		}
		bi.CanPlace = write && canEditTask(c, it.Assignee, "")
		seen[k] = true
		out = append(out, bi)
	}
	return out, nil
}

func workListToBoardItem(it model.WorkListItem, today string) boardItem {
	day := model.WorkItemScheduledDate(it)
	t := model.WorkTask{
		Title:       it.Title,
		Assignee:    it.Assignee,
		Status:      it.MappedStatus,
		WorkDate:    day,
		DueDate:     it.DueDate,
		OrgID:       it.OrgID,
		OrgName:     it.OrgName,
		CustomerID:  it.CustomerID,
		ProjectID:   it.ProjectID,
		SourceID:    it.RefID,
		WorkGroupID: it.WorkGroupID,
	}
	if t.Status == "" {
		t.Status = it.Status
	}
	switch it.Prefix {
	case model.WorkPrefixAS:
		t.SourceType = model.WBSourceAS
		t.WorkType = model.WBWorkAS
	case model.WorkPrefixMaintenance:
		t.SourceType = model.WBSourceMaintenance
		t.WorkType = model.WBWorkMaintenance
	case model.WorkPrefixSales:
		t.SourceType = model.WBSourceSalesActivity
		t.WorkType = model.WBWorkSales
	case model.WorkPrefixProjectWork:
		t.WorkType = model.WBWorkProjectWork
		t.TaskID = it.RefID
	case model.WorkPrefixGeneral:
		t.WorkType = model.WBWorkAdmin
		t.TaskID = it.RefID
	default:
		t.WorkType = model.WBWorkAdmin
		t.TaskID = it.RefID
	}
	bi := buildBoardItem(nil, t, nil, "", today)
	href := strings.TrimSpace(it.Href)
	if href == "" {
		href = t.DetailHref()
	}
	bi.Href = href
	bi.DedupKey = model.WorkListItemKey(it)
	bi.OverdueDays = it.DaysOverdue
	bi.PlaceKind = "task"
	bi.PlaceRef = it.RefID
	if it.Prefix == model.WorkPrefixAS {
		bi.PlaceKind = model.WBSourceAS
	}
	if it.Prefix == model.WorkPrefixMaintenance {
		bi.PlaceKind = model.WBSourceMaintenance
	}
	if it.Prefix == model.WorkPrefixConfirm || it.Prefix == model.WorkPrefixSupport {
		bi.Href = "/as/work/" + it.RefID + "/action"
	}
	if it.Prefix == model.WorkPrefixAS && (bi.Href == "" || bi.Href == "#") {
		bi.Href = asOpenHref(it.RefID)
	}
	bi.DeleteKey, bi.DeleteDisabledReason = deleteKeyForWorkList(it, t)
	return bi
}

func sortListBoardItems(items []boardItem) {
	var late, dated, undated []boardItem
	for _, it := range items {
		if it.Overdue {
			late = append(late, it)
			continue
		}
		d := strings.TrimSpace(it.Task.WorkDate)
		if d == "" {
			d = strings.TrimSpace(it.Task.DueDate)
		}
		if d == "" || it.Unplaced {
			undated = append(undated, it)
			continue
		}
		dated = append(dated, it)
	}
	sort.SliceStable(late, func(i, j int) bool {
		return strings.TrimSpace(late[i].Task.WorkDate) < strings.TrimSpace(late[j].Task.WorkDate)
	})
	sort.SliceStable(dated, func(i, j int) bool {
		di, dj := strings.TrimSpace(dated[i].Task.WorkDate), strings.TrimSpace(dated[j].Task.WorkDate)
		if di != dj {
			return di < dj
		}
		return dated[i].Task.Title < dated[j].Task.Title
	})
	ordered := make([]boardItem, 0, len(items))
	ordered = append(ordered, late...)
	ordered = append(ordered, dated...)
	ordered = append(ordered, undated...)
	copy(items, ordered)
}

func boardMineEmptyAllCount(h *WorkboardHandler, c echo.Context, from, to string) int {
	if h == nil {
		return 0
	}
	allScope := resolveBoardScope(c)
	allScope.ScopeAll = true
	allScope.AssigneeFilter = ""
	allScope.MineParam = "0"
	all, err := h.collectBoardEntriesAuto(c, from, to, allScope, false)
	if err != nil {
		return 0
	}
	return len(all.Placed) + len(all.Unplaced) + len(all.Overdue)
}
