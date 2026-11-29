package handler

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/appclock"
	"customer-support/internal/model"
	"customer-support/internal/repository"
)

const (
	boardViewPeople  = "people"
	boardViewProject = "project"
	boardViewWeekly  = "weekly"
)

type boardMntStat struct {
	Month      int
	Target     int
	Done       int
	Incomplete int
	Overdue    int
	Unassigned int
	RateLabel  string
	RateValue  float64
}

type boardLeavePerson struct {
	Name string
	Kind string
	Date string
}

type meetingProjectGroup struct {
	Badges        []repository.BadgeCount // 하부 업무 배지가 붙은 사이트 수 요약(95-179D)
	ProjectID     string
	Label         string
	Assignees     []string
	AssigneeLine  string
	Count         int
	Unlinked      bool
	SiteBased     bool
	NeedSelectN   int
	KindLine      string
	PlanYear      int
	OrderingParty string
	SiteCount     int
	Status        string
	DistLine      string
	ProgressLine  string
	Items         []model.WorkListItem
	StatBoxes     []meetingStatBox
}

type boardPage struct {
	View            string
	From            string
	To              string
	WeekStart       string
	Kind            []string
	WithWeekly      bool
	Print           bool
	CanTeam         bool
	Role            string
	ShowOrgTabs     bool
	ShowOrgSelect   bool
	OrgLocked       bool
	OrgLabel        string
	ViewOrgID       string
	Orgs            []model.Org
	Items           []model.WorkListItem
	PeopleGroups    []meetingAssigneeGroup
	ProjectGroups   []meetingProjectGroup
	PeopleN         int
	ProjectN        int
	ItemN           int
	Facts           meetingFactsView // 95-250: 공용 집계 결과(보고서 미포함 표시 등)
	CancelledN      int // 95-227: 목록에 포함된 취소 건수(주간 업무 보고서는 취소를 뺀다)
	SchedN          int
	Mnt             boardMntStat
	Leaves          []boardLeavePerson
	LeaveNames      map[string]bool
	NeedSelectN     int
	SiteBasedN      int
	UnlinkedN       int
	UnlinkedNoSiteN int
	KindSummary     string
	DoneGroups      []meetingAssigneeGroup
	PlanGroups      []meetingAssigneeGroup
	OverdueGroups   []meetingAssigneeGroup
	ShowLeave       bool
	ShowMnt         bool
	ShowWork        bool
	ReadOnly        bool
	Src             string
	ExecView        string
	ExecOrg         string
	ExecDate        string
}

func (h *MeetingHandler) fillProjectProgress(groups []meetingProjectGroup, from, to time.Time) {
	if h == nil || h.projects == nil || len(groups) == 0 {
		return
	}
	var ids []string
	for _, g := range groups {
		if strings.TrimSpace(g.ProjectID) != "" && !g.Unlinked {
			ids = append(ids, g.ProjectID)
		}
	}
	today := time.Now().Format("2006-01-02")
	lines, err := h.projects.ProgressLines(ids, from.Format("2006-01-02"), to.Format("2006-01-02"), today, holidayBiz())
	if err != nil {
		return
	}
	badges, _ := h.projects.BadgeSummary(ids)
	for i := range groups {
		groups[i].ProgressLine = lines[groups[i].ProjectID].Text
		groups[i].Badges = badges[groups[i].ProjectID]
	}
}

func (h *MeetingHandler) Board(c echo.Context) error {
	p, err := h.loadBoard(c)
	if err != nil {
		return err
	}
	return c.Render(http.StatusOK, "meeting/board.html", p.tplData(c))
}

func (h *MeetingHandler) BoardWrite(c echo.Context) error {
	return echo.NewHTTPError(http.StatusForbidden, "업무 회의 화면은 조회만 할 수 있습니다")
}

func (h *MeetingHandler) loadBoard(c echo.Context) (*boardPage, error) {
	from, to := parseBoardRange(c)
	view := parseMeetingBoardView(c.QueryParam("view"))
	kinds := parseBoardKinds(c)
	withWeekly := c.QueryParam("with_weekly") == "1" || view == boardViewWeekly
	printMode := c.QueryParam("print") == "1"

	opts, users, canTeam, orgScope, showOrgPick, orgs := h.meetingPicker(c)
	_ = opts
	selected := resolveMeetingAssignee(c, users)
	var mineUID string
	var mineKeys []string
	if canTeam {
		mineUID, mineKeys = meetingAssigneeKeys(selected, users)
	} else {
		mineUID, mineKeys = meetingSelfKeys(c, users)
	}

	if h.groups != nil {
		injectGroupMaps(c, h.groups)
	}

	items, err := h.collectBoardItems(from, to, mineUID, mineKeys)
	if err != nil {
		return nil, err
	}
	items = h.filterMeetingOrg(c, items)
	items = filterBoardKind(items, kinds)
	items = uniqueWorkItems(items)
	if !canTeam && !viewGroupInclude(c) {
		items = filterPersonalOnlyWork(items, mineUID, mineKeys)
	}

	sched, err := h.collectScheduledRange(from, to, mineUID, mineKeys)
	if err != nil {
		return nil, err
	}
	sched = uniqueWorkItems(h.filterMeetingOrg(c, filterBoardKind(sched, kinds)))
	if !canTeam && !viewGroupInclude(c) {
		sched = filterPersonalOnlyWork(sched, mineUID, mineKeys)
	}

	order := assignableNameOrder(users)
	if !canTeam {
		if n := meetingSelfName(c); n != "" {
			order = []string{n}
		}
	}
	people := groupWorkItemsByAssignee(items, order)
	projects, needSel, siteN := h.groupWorkItemsByProject(items)
	h.fillProjectProgress(projects, from, to)
	attachMeetingProjectStatBoxes(projects)
	factsView := h.applyWeeklyFacts(c, &projects, orgScope, from, to)
	unlinkedN, unlinkedNoSite := meetingUnlinkedCounts(projects, needSel)

	lastFrom, lastTo := model.LastISOWeekRange(from)
	lastDone, err := h.collectCompletedRange(lastFrom, lastTo, mineUID, mineKeys)
	if err != nil {
		return nil, err
	}
	mon, sun := meetingWeekMonSun(from) // 95-250: 업무 회의 한 주는 월~일(주말 근무 포함)
	planned, err := h.collectScheduledRange(mon, sun, mineUID, mineKeys)
	if err != nil {
		return nil, err
	}
	overdue, err := h.collectWeekOverdue(mon, mineUID, mineKeys)
	if err != nil {
		return nil, err
	}
	lastDone = uniqueWorkItems(h.filterMeetingOrg(c, lastDone))
	planned = uniqueWorkItems(h.filterMeetingOrg(c, planned))
	overdue = uniqueWorkItems(h.filterMeetingOrg(c, overdue))

	role := currentRole(c)
	p := &boardPage{
		View:            view,
		From:            from.Format("2006-01-02"),
		To:              to.Format("2006-01-02"),
		WeekStart:       mon.Format("2006-01-02"),
		Kind:            kinds,
		WithWeekly:      withWeekly,
		Print:           printMode,
		CanTeam:         canTeam,
		Role:            role,
		ShowOrgTabs:     role == model.RoleCLevel,
		ShowOrgSelect:   showOrgPick && role != model.RoleCLevel,
		OrgLocked:       !showOrgPick && canTeam && role != model.RoleCLevel,
		OrgLabel:        orgViewLabel(c, orgs),
		ViewOrgID:       orgScope,
		Orgs:            orgs,
		Items:           items,
		PeopleGroups:    people,
		ProjectGroups:   projects,
		PeopleN:         meetingGroupCount(people),
		ProjectN:        meetingProjectCount(projects),
		ItemN:           len(items),
		CancelledN:      countCancelledBoardItems(items),
		SchedN:          len(sched),
		DoneGroups:      groupWorkItemsByAssignee(lastDone, order),
		PlanGroups:      groupWorkItemsByAssignee(planned, order),
		OverdueGroups:   groupWorkItemsByAssignee(overdue, order),
		ShowLeave:       boardPanelOn(c, "show_leave"),
		ShowMnt:         boardPanelOn(c, "show_mnt"),
		ShowWork:        boardPanelOn(c, "show_work"),
		ReadOnly:        role == model.RoleCLevel || isReadOnly(c),
		NeedSelectN:     needSel,
		SiteBasedN:      siteN,
		UnlinkedN:       unlinkedN,
		UnlinkedNoSiteN: unlinkedNoSite,
		KindSummary:     meetingKindSummaryFor(items, factsView),
		Facts:           factsView,
		Src:             "",
		ExecView:        "",
		ExecOrg:         "",
		ExecDate:        "",
	}
	if strings.TrimSpace(c.QueryParam("src")) == "exec" {
		p.Src = "exec"
		p.ExecView = parseExecDashView(c.QueryParam("exec_view"))
		p.ExecOrg = execFocusOrg(c.QueryParam("exec_org"))
		p.ExecDate = strings.TrimSpace(c.QueryParam("exec_date"))
		if p.ExecDate == "" {
			p.ExecDate = p.From
		}
		if p.ExecOrg == "" {
			p.ExecOrg = execFocusOrg(p.ViewOrgID)
		}
	}
	if p.OrgLocked && p.OrgLabel == "" {
		p.OrgLabel = model.OrgNameLibrary
	}
	p.Mnt = h.boardMntStats(c, items, from)
	p.Leaves, p.LeaveNames = h.boardLeaves(c, from, to)
	return p, nil
}

func (p *boardPage) tplData(c echo.Context) map[string]interface{} {
	if p == nil {
		p = &boardPage{}
	}
	q := p.navQuery()
	data := map[string]interface{}{
		"Title":           "업무 회의",
		"Active":          NavMeetingBoard,
		"View":            p.View,
		"From":            p.From,
		"To":              p.To,
		"WeekStart":       p.WeekStart,
		"Kind":            p.Kind,
		"KindAll":         len(p.Kind) == 0,
		"WithWeekly":      p.WithWeekly,
		"Print":           p.Print,
		"CanTeam":         p.CanTeam,
		"Role":            p.Role,
		"ShowOrgTabs":     p.ShowOrgTabs,
		"ShowOrgSelect":   p.ShowOrgSelect,
		"OrgLocked":       p.OrgLocked,
		"OrgLabel":        p.OrgLabel,
		"ViewOrgID":       p.ViewOrgID,
		"Orgs":            p.Orgs,
		"PeopleGroups":    p.PeopleGroups,
		"ProjectGroups":   p.ProjectGroups,
		"PeopleN":         p.PeopleN,
		"ProjectN":        p.ProjectN,
		"ItemN":           p.ItemN,
		"CancelledN":      p.CancelledN,
		"Facts":           p.Facts,
		"WeeklyWeek":      weeklyWeekForBoard(p.From),
		"SchedN":          p.SchedN,
		"Mnt":             p.Mnt,
		"Leaves":          p.Leaves,
		"LeaveNames":      p.LeaveNames,
		"DoneGroups":      p.DoneGroups,
		"PlanGroups":      p.PlanGroups,
		"OverdueGroups":   p.OverdueGroups,
		"ShowLeave":       p.ShowLeave,
		"ShowMnt":         p.ShowMnt,
		"ShowWork":        p.ShowWork,
		"ReadOnly":        p.ReadOnly,
		"NavQ":            template.URL(q),
		"Src":             p.Src,
		"ExecView":        p.ExecView,
		"ExecOrg":         p.ExecOrg,
		"ExecDate":        p.ExecDate,
		"ExcelHref":       "/meeting/board.xlsx?" + q,
		"PrintHref":       "/meeting/board?" + boardQueryWith(q, "print", "1"),
		"PeopleHref":      "/meeting/board?" + boardQueryWith(q, "view", boardViewPeople),
		"NeedSelectN":     p.NeedSelectN,
		"SiteBasedN":      p.SiteBasedN,
		"UnlinkedN":       p.UnlinkedN,
		"UnlinkedNoSiteN": p.UnlinkedNoSiteN,
		"KindSummary":     p.KindSummary,
		"ProjectHref":     "/meeting/board?" + boardQueryWith(q, "view", boardViewProject),
		"WeeklyHref":      "/meeting/board?" + boardQueryWith(q, "view", boardViewWeekly),
		"ScopeNote":       boardScopeNote(p),
		"KindAS":          boardKindOn(p.Kind, model.WorkPrefixAS),
		"KindMnt":         boardKindOn(p.Kind, model.WorkPrefixMaintenance),
		"KindWork":        boardKindOn(p.Kind, model.WorkPrefixProjectWork),
		"KindSales":       boardKindOn(p.Kind, model.WorkPrefixSales),
		"KindGeneral":     boardKindOn(p.Kind, model.WorkPrefixGeneral),
		"KindSupport":     boardKindOn(p.Kind, model.WorkPrefixSupport),
	}
	return attachViewGroup(c, data)
}

func boardScopeNote(p *boardPage) string {
	if p == nil {
		return "전체 업무 기준"
	}
	if !p.CanTeam {
		return "내 담당 업무"
	}
	if p.ShowOrgTabs || p.ShowOrgSelect {
		if p.ViewOrgID == "" || p.ViewOrgID == repository.OrgAll {
			return "전체 조직 · 조회 전용"
		}
		return p.OrgLabel + " · 조회 전용"
	}
	if p.OrgLocked {
		return p.OrgLabel
	}
	return "전체 업무 기준"
}

func (p *boardPage) navQuery() string {
	v := url.Values{}
	if p == nil {
		return ""
	}
	v.Set("from", p.From)
	v.Set("to", p.To)
	v.Set("view", p.View)
	if p.ViewOrgID != "" && (p.ShowOrgTabs || p.ShowOrgSelect) {
		v.Set("view_org_id", p.ViewOrgID)
	}
	for _, k := range p.Kind {
		v.Add("kind", k)
	}
	if p.WithWeekly && p.View != boardViewWeekly {
		v.Set("with_weekly", "1")
	}
	if !p.ShowLeave {
		v.Set("show_leave", "0")
	}
	if !p.ShowMnt {
		v.Set("show_mnt", "0")
	}
	if !p.ShowWork {
		v.Set("show_work", "0")
	}
	if p.Src == "exec" {
		v.Set("src", "exec")
		if p.ExecView != "" {
			v.Set("exec_view", p.ExecView)
		}
		if p.ExecOrg != "" {
			v.Set("exec_org", p.ExecOrg)
		}
		if p.ExecDate != "" {
			v.Set("exec_date", p.ExecDate)
		}
	}
	return v.Encode()
}

func boardQueryWith(base, key, val string) string {
	v, _ := url.ParseQuery(base)
	if val == "" {
		v.Del(key)
	} else {
		v.Set(key, val)
	}
	return v.Encode()
}

func parseMeetingBoardView(s string) string {
	switch strings.TrimSpace(s) {
	case boardViewProject:
		return boardViewProject
	case boardViewWeekly:
		return boardViewWeekly
	default:
		return boardViewPeople
	}
}

func parseBoardKinds(c echo.Context) []string {
	raw := c.QueryParams()["kind"]
	if len(raw) == 0 {
		s := strings.TrimSpace(c.QueryParam("kind"))
		if s != "" {
			raw = strings.Split(s, ",")
		}
	}
	allow := map[string]bool{
		model.WorkPrefixAS: true, model.WorkPrefixMaintenance: true,
		model.WorkPrefixProjectWork: true, model.WorkPrefixSales: true,
		model.WorkPrefixGeneral: true, model.WorkPrefixSupport: true,
		model.WorkPrefixConfirm: true,
	}
	var out []string
	seen := map[string]bool{}
	for _, k := range raw {
		k = strings.TrimSpace(k)
		if k == "" || k == "all" || seen[k] || !allow[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

func boardKindOn(kinds []string, prefix string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if k == prefix {
			return true
		}
	}
	return false
}

func boardPanelOn(c echo.Context, key string) bool {
	v := strings.TrimSpace(c.QueryParam(key))
	if v == "0" || v == "off" || v == "false" {
		return false
	}
	return true
}

func parseBoardRange(c echo.Context) (time.Time, time.Time) {
	fromS := strings.TrimSpace(c.QueryParam("from"))
	toS := strings.TrimSpace(c.QueryParam("to"))
	if fromS == "" && toS == "" {
		return meetingWeekMonSun(parseMeetingAnchor(c.QueryParam("date")))
	}
	if fromS == "" {
		fromS = toS
	}
	if toS == "" {
		toS = fromS
	}
	from := parseMeetingAnchor(fromS)
	to := parseMeetingAnchor(toS)
	if to.Before(from) {
		from, to = to, from
	}
	if to.Sub(from) > 93*24*time.Hour {
		to = from.AddDate(0, 0, 92)
	}
	return from, to
}

func (h *MeetingHandler) collectBoardItems(from, to time.Time, uid string, keys []string) ([]model.WorkListItem, error) {
	sched, err := h.collectScheduledRange(from, to, uid, keys)
	if err != nil {
		return nil, err
	}
	done, err := h.collectCompletedRange(from.Format("2006-01-02"), to.Format("2006-01-02"), uid, keys)
	if err != nil {
		return nil, err
	}
	return uniqueWorkItems(append(sched, done...)), nil
}

func uniqueWorkItems(items []model.WorkListItem) []model.WorkListItem {
	seen := map[string]bool{}
	var out []model.WorkListItem
	for _, it := range items {
		k := model.WorkListItemKey(it)
		if k == ":" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, it)
	}
	return out
}

func filterBoardKind(items []model.WorkListItem, kinds []string) []model.WorkListItem {
	if len(kinds) == 0 {
		return items
	}
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	var out []model.WorkListItem
	for _, it := range items {
		if want[it.Prefix] {
			out = append(out, it)
		}
	}
	return out
}

func (h *MeetingHandler) groupWorkItemsByProject(items []model.WorkListItem) (groups []meetingProjectGroup, needSelect, siteBased int) {
	seen := map[string]bool{}
	order := []string{}
	bags := map[string]*meetingProjectGroup{}
	assignSeen := map[string]map[string]bool{}
	var custIDs []string
	for _, it := range items {
		if strings.TrimSpace(it.ProjectID) == "" {
			custIDs = append(custIDs, it.CustomerID)
		}
	}
	siteMap := map[string][]string{}
	if h != nil && h.wb != nil {
		siteMap = h.wb.ListActiveSiteProjectIDsByCustomers(custIDs)
	}
	var nameIDs []string
	for _, it := range items {
		k := model.WorkListItemKey(it)
		if seen[k] {
			continue
		}
		seen[k] = true
		pid, viaSite, need := repository.ResolveMeetingDisplayProject(it, siteMap)
		if need {
			needSelect++
		}
		if viaSite {
			siteBased++
		}
		key := pid
		if key == "" {
			key = "_"
		}
		g, ok := bags[key]
		if !ok {
			g = &meetingProjectGroup{ProjectID: pid, Label: "사업 미연결", Unlinked: pid == ""}
			bags[key] = g
			order = append(order, key)
			assignSeen[key] = map[string]bool{}
			if pid != "" {
				nameIDs = append(nameIDs, pid)
			}
		}
		if viaSite {
			g.SiteBased = true
		}
		if need {
			g.NeedSelectN++
		}
		g.Items = append(g.Items, it)
		g.Count++
		if a := strings.TrimSpace(it.Assignee); a != "" && !assignSeen[key][a] {
			assignSeen[key][a] = true
			g.Assignees = append(g.Assignees, a)
		}
	}
	metas := map[string]repository.MeetingProjectMeta{}
	if h != nil && h.wb != nil {
		metas = h.wb.MeetingProjectMeta(nameIDs)
	}
	for _, key := range order {
		g := bags[key]
		if g.ProjectID != "" {
			m := metas[g.ProjectID]
			if m.Name != "" {
				g.Label = m.Name
			} else {
				g.Label = g.ProjectID
			}
			g.PlanYear = m.PlanYear
			g.OrderingParty = m.OrderingParty
			g.SiteCount = m.SiteCount
			g.Status = m.Status
			g.DistLine = meetingProjectDistLine(*g)
		} else {
			g.KindLine = meetingUnlinkedKindLine(g.Items)
		}
		g.AssigneeLine = strings.Join(g.Assignees, ", ")
		groups = append(groups, *g)
	}
	return groups, needSelect, siteBased
}

func meetingUnlinkedCounts(groups []meetingProjectGroup, needSelect int) (unlinked, noSite int) {
	for _, g := range groups {
		if g.Unlinked {
			unlinked = g.Count
		}
	}
	noSite = unlinked - needSelect
	if noSite < 0 {
		noSite = 0
	}
	return unlinked, noSite
}

func meetingProjectDistLine(g meetingProjectGroup) string {
	parts := []string{fmt.Sprintf("사이트 등록 %d건", g.SiteCount)}
	if g.PlanYear > 0 {
		parts = append(parts, fmt.Sprintf("%d년", g.PlanYear))
	}
	if strings.TrimSpace(g.OrderingParty) != "" {
		parts = append(parts, strings.TrimSpace(g.OrderingParty))
	}
	return strings.Join(parts, " · ")
}

func meetingProjectCount(groups []meetingProjectGroup) int {
	n := 0
	for _, g := range groups {
		n += g.Count
	}
	return n
}

func (h *MeetingHandler) boardMntStats(c echo.Context, items []model.WorkListItem, from time.Time) boardMntStat {
	st := boardMntStat{RateLabel: "—"}
	if h == nil || h.stats == nil {
		return st
	}
	org := currentOrg(c)
	quota, cum, month, err := h.stats.CompanyMntMonthProgress(org, from)
	if err != nil {
		return st
	}
	st.Month = month
	st.Target = quota
	st.Done = cum
	st.Incomplete = quota - cum
	if st.Incomplete < 0 {
		st.Incomplete = 0
	}
	if quota > 0 {
		st.RateValue = repository.ProgressPct(cum, quota)
		st.RateLabel = strconv.FormatFloat(st.RateValue, 'f', 1, 64) + "%"
	}
	today := time.Now().In(from.Location()).Format("2006-01-02")
	seen := map[string]bool{}
	for _, it := range items {
		if it.Prefix != model.WorkPrefixMaintenance {
			continue
		}
		k := model.WorkListItemKey(it)
		if seen[k] {
			continue
		}
		seen[k] = true
		if meetingItemComplete(it) {
			continue
		}
		d := model.WorkItemScheduledDate(it)
		if d != "" && d < today {
			st.Overdue++
		}
		if strings.TrimSpace(it.Assignee) == "" {
			st.Unassigned++
		}
	}
	st.Unassigned += h.countOpenMonthTargets(org, from.Year(), month)
	return st
}

func (h *MeetingHandler) countOpenMonthTargets(org string, year, month int) int {
	if h == nil || h.stats == nil || h.stats.DB() == nil || year < 1 || month < 1 {
		return 0
	}
	q := `SELECT COUNT(*) FROM maintenance_month_targets t
		WHERE t.year=? AND t.month=? AND (t.cancelled_at IS NULL OR TRIM(t.cancelled_at)='')
		  AND NOT EXISTS (
		    SELECT 1 FROM maintenance_visits v
		     WHERE v.customer_id=t.customer_id
		       AND CAST(strftime('%Y', v.visit_date) AS INTEGER)=t.year
		       AND CAST(strftime('%m', v.visit_date) AS INTEGER)=t.month
		  )`
	args := []interface{}{year, month}
	if org != "" && org != repository.OrgAll {
		q += ` AND (t.org_id=? OR t.org_id='')`
		args = append(args, org)
	}
	var n int
	if err := h.stats.DB().QueryRow(q, args...).Scan(&n); err != nil {
		return 0
	}
	return n
}

func (h *MeetingHandler) boardLeaves(c echo.Context, from, to time.Time) ([]boardLeavePerson, map[string]bool) {
	names := map[string]bool{}
	if h == nil || h.leaves == nil {
		return nil, names
	}
	items, err := h.leaves.ListInRange(from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil || len(items) == 0 {
		return nil, names
	}
	allow := map[string]bool{}
	org := currentOrg(c)
	if org != "" && org != repository.OrgAll && h.userRepo != nil {
		if list, err := h.userRepo.ListAssignable(org); err == nil {
			for _, u := range list {
				if n := strings.TrimSpace(u.FullName); n != "" {
					allow[n] = true
				}
				if id := strings.TrimSpace(u.UserID); id != "" {
					allow[id] = true
				}
			}
		}
	}
	var out []boardLeavePerson
	seen := map[string]bool{}
	for _, it := range items {
		n := strings.TrimSpace(it.UserName)
		if n == "" {
			n = strings.TrimSpace(it.UserID)
		}
		if n == "" {
			continue
		}
		if len(allow) > 0 && !allow[n] && !allow[strings.TrimSpace(it.UserID)] {
			continue
		}
		key := n + "|" + it.Date
		if seen[key] {
			continue
		}
		seen[key] = true
		names[n] = true
		out = append(out, boardLeavePerson{Name: n, Kind: model.LeaveBadgeText(n, it.Kind), Date: it.Date})
	}
	return out, names
}

func boardReceiptText(it model.WorkListItem) string {
	d := model.WorkItemScheduledDate(it)
	body := strings.TrimSpace(it.Title)
	if body == "" {
		body = strings.TrimSpace(it.Content)
	}
	return strings.TrimSpace(d + " " + body)
}

func boardActionText(it model.WorkListItem) string {
	d := strings.TrimSpace(it.CompleteDate)
	lab := strings.TrimSpace(it.StatusLabel)
	if lab == "" {
		lab = strings.TrimSpace(it.Status)
	}
	return strings.TrimSpace(d + " " + lab)
}

func boardItemHref(it model.WorkListItem) string {
	if strings.TrimSpace(it.Href) != "" {
		return it.Href
	}
	if it.Prefix == model.WorkPrefixAS && it.RefID != "" {
		return model.ASOpenHref(it.RefID)
	}
	return "#"
}

// countCancelledBoardItems 업무 회의 목록에 들어 있는 취소 건수. 주간 업무 보고서 통계는 취소를 세지 않는다.
func countCancelledBoardItems(items []model.WorkListItem) int {
	n := 0
	for _, it := range items {
		switch strings.ToLower(strings.TrimSpace(it.Status)) {
		case "cancelled", "canceled", "cancel":
			n++
			continue
		}
		if strings.TrimSpace(it.StatusLabel) == "취소" {
			n++
		}
	}
	return n
}

// weeklyWeekForBoard 업무 회의 범위 시작일이 속한 주의 「회의일」(= 그 다음 월요일). 주간 업무 보고서의 선택값이다.
func weeklyWeekForBoard(from string) string {
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(from), time.Local)
	if err != nil {
		return ""
	}
	return model.CalendarMonday(t).AddDate(0, 0, 7).Format("2006-01-02")
}

// meetingWeekMonSun 업무 회의 기본 구간: 그 주 월요일~일요일.
func meetingWeekMonSun(anchor time.Time) (time.Time, time.Time) {
	mon := model.CalendarMonday(anchor)
	return mon, mon.AddDate(0, 0, 6)
}

// meetingFactsView 업무 회의가 주간 업무 보고서와 같은 공용 집계를 썼는지, 보고서에 빠진 사업은 무엇인지.
type meetingFactsView struct {
	Used          bool
	To            string   // 집계 종료일(오늘로 자른 값)
	Clipped       bool     // 구간 끝이 오늘 이후라 오늘까지만 집계했다
	NoRowNames    []string // 집계에는 있으나 보고서에 사업 행이 없는 사업
	NoRowItemN    int      // 위 사업의 항목 수
	UnlinkedItemN int      // 사업이 연결되지 않은 항목 수
	MissingN      int      // 보고서 미포함 건수(= NoRowItemN + UnlinkedItemN)
	Kinds         map[string]int // 종류별 전체 건수(정기점검·AS·작업·행정/지원·영업)
}

// applyWeeklyFacts 사업별 통계 박스·건수를 공용 집계로 바꾼다(주간 업무 보고서와 같은 쿼리). 조직이 정해진 화면에서만 쓴다.
func (h *MeetingHandler) applyWeeklyFacts(c echo.Context, groups *[]meetingProjectGroup, orgScope string, from, to time.Time) meetingFactsView {
	var v meetingFactsView
	org := strings.TrimSpace(orgScope)
	if h == nil || h.stats == nil || org == "" || org == repository.OrgAll {
		return v
	}
	toS := to.Format("2006-01-02")
	today := appclock.Now().Format("2006-01-02")
	if toS > today {
		toS, v.Clipped = today, true
	}
	facts, err := h.stats.CollectWeeklyFacts(org, from.Format("2006-01-02"), toS)
	if err != nil {
		return v
	}
	v.Used, v.To = true, toS
	v.Kinds = facts.KindTotals()
	have := map[string]bool{}
	for i := range *groups {
		g := &(*groups)[i]
		if g.Unlinked || strings.TrimSpace(g.ProjectID) == "" {
			continue
		}
		have[g.ProjectID] = true
		fb := facts.Boxes(g.ProjectID)
		if g.SiteBased && boxesItemCount(fb) == 0 {
			continue // 사이트 등록으로만 짐작한 묶음(저장된 사업 연결이 없음)은 보고서가 세지 않는다. 목록 항목 그대로 둔다.
		}
		g.StatBoxes = meetingBoxesFromFacts(fb)
		if n := boxesTotal(g.StatBoxes); n > 0 {
			g.Count = n
		}
	}
	// 집계에는 있는데 업무 회의 목록에 없는 사업(예: 지난주에서 넘어온 진행 중 AS)도 같은 건수로 보여 준다.
	for _, pid := range facts.ProjectIDs() {
		if have[pid] {
			continue
		}
		boxes := meetingBoxesFromFacts(facts.Boxes(pid))
		*groups = append(*groups, meetingProjectGroup{ProjectID: pid, Label: facts.Names[pid], Count: boxesTotal(boxes), StatBoxes: boxes})
	}
	v.UnlinkedItemN = facts.UnlinkedCount()
	if rowIDs, err := h.stats.ReportProjectIDs(org); err == nil {
		for _, pid := range facts.ProjectIDs() {
			if rowIDs[pid] {
				continue
			}
			v.NoRowNames = append(v.NoRowNames, firstNonEmptyStr(facts.Names[pid], pid))
			v.NoRowItemN += boxesTotal(meetingBoxesFromFacts(facts.Boxes(pid)))
		}
	}
	v.MissingN = v.NoRowItemN + v.UnlinkedItemN
	return v
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// meetingKindSummaryFor 공용 집계를 썼으면 그 합계로, 아니면 목록 항목으로 종류별 건수를 만든다.
func meetingKindSummaryFor(items []model.WorkListItem, v meetingFactsView) string {
	if !v.Used {
		return meetingKindSummary(items)
	}
	k := v.Kinds
	return fmt.Sprintf("정기점검 %d · AS %d · 작업 %d · 행정/지원 %d · 영업 %d", k["mnt"], k["as"], k["work"], k["admin"], k["sales"])
}

func boxesItemCount(boxes []model.CompanyWeeklyStatBox) int {
	n := 0
	for _, b := range boxes {
		n += len(b.Items)
	}
	return n
}
