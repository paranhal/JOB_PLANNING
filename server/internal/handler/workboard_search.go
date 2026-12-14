package handler

import (
	"html"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

// 95-267: 업무관리 검색. 화면 필터(현재 기간)와 전체 기간 검색이 repository.MatchTaskTerms 를 함께 쓴다.

const boardSearchPageSize = 50

// boardSearchHit 현재 보기 항목이 검색어와 일치하는지. 담당 재배정 표시로 이름을 감춘 항목은 담당자 이름으로 일치시키지 않는다.
func boardSearchHit(hay repository.TaskSearchHay, masked bool, terms []string) bool {
	if masked {
		hay = hay.HideAssignees()
	}
	return repository.MatchTaskTerms(hay, terms)
}

// boardSearchMatcher 현재 기간에 모인 항목들의 검색 대상 문자열을 한 번에 읽어 판정 함수를 만든다.
func (h *WorkboardHandler) boardSearchMatcher(e boardEntries, terms []string) func(boardItem) bool {
	if len(terms) == 0 {
		return func(boardItem) bool { return true }
	}
	var tasks []model.WorkTask
	seen := map[string]bool{}
	for _, list := range [][]boardItem{e.Placed, e.Overdue, e.Unplaced, e.Exec} {
		for _, it := range list {
			if id := it.Task.TaskID; !seen[id] {
				seen[id] = true
				tasks = append(tasks, it.Task)
			}
		}
	}
	hays, _ := h.repo.TaskSearchHays(tasks)
	var chk *repository.AssigneeOrgChecker
	if h.userRepo != nil {
		chk = h.userRepo.AssigneeOrgChecker()
	}
	return func(it boardItem) bool {
		hay, ok := hays[it.Task.TaskID]
		if !ok {
			hay = repository.TaskSearchHay{TaskID: it.Task.TaskID, Title: it.Task.Title, Description: it.Task.Description,
				Customer: it.Task.OrgName, Sites: it.Task.SiteLine, Project: it.Task.ProjectName, Assignees: []string{it.Task.Assignee}}
		}
		return boardSearchHit(hay, boardItemNeedsReassign(chk, it), terms)
	}
}

// filterKanbanColumnsBySearch 칸반은 별도 경로(WorkListItem)라 카드 단위로 거른다. 업무 카드는 사이트·사업·참여자까지, 그 밖(AS·점검·영업)은 카드에 보이는 값으로 일치시킨다.
func (h *WorkboardHandler) filterKanbanColumnsBySearch(cols []RegisterKanbanColumn, terms []string) ([]RegisterKanbanColumn, int) {
	if len(terms) == 0 {
		total := 0
		for _, c := range cols {
			total += len(c.Items)
		}
		return cols, total
	}
	var ids []string
	for _, col := range cols {
		for _, card := range col.Items {
			if strings.HasPrefix(card.ItemKey, "task:") {
				ids = append(ids, strings.TrimPrefix(card.ItemKey, "task:"))
			}
		}
	}
	hays := h.repo.TaskSearchHaysByIDs(ids)
	total := 0
	for i := range cols {
		var keep []model.KanbanCard
		for _, card := range cols[i].Items {
			hay, ok := hays[strings.TrimPrefix(card.ItemKey, "task:")]
			if !ok || !strings.HasPrefix(card.ItemKey, "task:") {
				hay = repository.TaskSearchHay{TaskID: card.RefID, Title: card.Title, Description: card.Symptom,
					Customer: card.OrgName, Assignees: []string{card.Assignee}, ASNumber: card.RefNumber, Project: card.WorkGroupName}
			}
			if repository.MatchTaskTerms(hay, terms) {
				keep = append(keep, card)
			}
		}
		if keep == nil {
			keep = []model.KanbanCard{}
		}
		cols[i].Items = keep
		cols[i].Count = len(keep)
		total += len(keep)
	}
	return cols, total
}

type boardSearchRow struct {
	Item     boardItem
	Date     string
	DateHref string
	Snippet  string
}

func boardSearchDate(t model.WorkTask) string {
	for _, d := range []string{t.WorkDate, t.DueDate, t.ReceiptDate} {
		if d = strings.TrimSpace(d); d != "" {
			return firstISODateOf(d)
		}
	}
	return ""
}

func firstISODateOf(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

// SearchTasks GET /workboard/search — 기간 제한 없이 업무를 찾는다. 조직은 보드와 같은 workTaskVisibleOrgSQL,
// 개인/팀 범위·담당 재배정 가림은 보드와 같은 함수(applyBoardPeopleFilter·applyViewGroupToTasks·stampBoardAssigneeOrg)를 쓴다.
func (h *WorkboardHandler) SearchTasks(c echo.Context) error {
	q := strings.TrimSpace(c.QueryParam("q"))
	terms := repository.ParseSearchTerms(q)
	status := strings.TrimSpace(c.QueryParam("status"))
	wtype := strings.TrimSpace(c.QueryParam("type"))
	assignee := normalizeAssigneeFilter(c.QueryParam("who"))
	project := strings.TrimSpace(c.QueryParam("project"))
	from := model.NormalizeAppDate(c.QueryParam("from"))
	to := model.NormalizeAppDate(c.QueryParam("to"))
	page, _ := strconv.Atoi(strings.TrimSpace(c.QueryParam("page")))
	if page < 1 {
		page = 1
	}
	today := time.Now().Format(dateLayout)
	scope := h.withBoardMemberFilter(c, resolveBoardScope(c))

	tasks, hays, err := h.repo.SearchTasks(repository.TaskSearchFilter{
		OrgID: currentOrg(c), Terms: terms, WorkType: wtype, From: from, To: to,
	})
	if err != nil {
		return err
	}
	asIDs, mntIDs := collectASMntIDs(tasks)
	asStatus, _ := h.repo.ASStatusesByIDs(asIDs)
	mntDone, _ := h.repo.MaintenanceCompletedByIDs(mntIDs)
	var visible []model.WorkTask
	for _, t := range tasks {
		t2, ok := applyWorkboardSourceStatus(t, asStatus, mntDone)
		if !ok || t2.Status == model.WBTaskCancelled {
			continue
		}
		visible = append(visible, t2)
	}
	ids := taskIDsOf(visible)
	members := map[string][]model.WorkTaskMember{}
	if len(ids) > 0 {
		if m, e := h.repo.ListMembersByTaskIDs(ids); e == nil {
			members = m
		}
	}
	all := visible
	visible = applyBoardPeopleFilter(visible, members, scope)
	visible = applyViewGroupToTasks(c, all, visible, scope)

	var items []boardItem
	seen := map[string]bool{}
	for _, t := range visible {
		key := taskDedupKey(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		it := buildBoardItem(h.userRepo, t, members[t.TaskID], "", today)
		it.Members = members[t.TaskID]
		it.Href = t.DetailHref()
		if ds := model.TaskDelayState(t, today); ds.Delayed {
			it.Overdue = true
			it.OverdueDays = ds.Days
		}
		items = append(items, it)
	}
	stampBoardAssigneeOrg(h, items)
	// 감춘 담당자 이름으로만 일치한 건은 뺀다(이름 노출 방지).
	kept := items[:0:0]
	for _, it := range items {
		if it.AssigneeReassign && !repository.MatchTaskTerms(hays[it.Task.TaskID].HideAssignees(), terms) {
			continue
		}
		kept = append(kept, it)
	}
	items = kept

	// 필터 선택지는 범위·조직이 이미 걸러진 결과에서만 만든다(타 조직 사업·사람 이름이 선택지로 새지 않는다).
	projOpts := map[string]string{}
	var projOrder []string
	whoOpts := map[string]bool{}
	var whoOrder []string
	for _, it := range items {
		if p := strings.TrimSpace(it.Task.ProjectID); p != "" && projOpts[p] == "" {
			projOpts[p] = firstNonEmptyStr(it.Task.ProjectName, p)
			projOrder = append(projOrder, p)
		}
		for _, n := range searchNamesOf(it) {
			if !whoOpts[n] {
				whoOpts[n] = true
				whoOrder = append(whoOrder, n)
			}
		}
	}

	// 선택한 사업에 결과가 없어도 선택 상태를 유지한다. 이름은 조직 범위 밖일 수 있어 쓰지 않는다.
	if project != "" && projOpts[project] == "" {
		projOpts[project] = "선택한 사업"
		projOrder = append(projOrder, project)
	}

	var rows []boardSearchRow
	for _, it := range items {
		if project != "" && strings.TrimSpace(it.Task.ProjectID) != project {
			continue
		}
		if assignee != "" && !searchHasName(it, assignee) {
			continue
		}
		if !searchStatusOK(it, status) {
			continue
		}
		d := boardSearchDate(it.Task)
		row := boardSearchRow{Item: it, Date: d}
		if d != "" {
			row.DateHref = boardModeURL(boardDisplaySchedule, boardRangeDay, d, url.Values{})
		}
		if hay, ok := hays[it.Task.TaskID]; ok && len(terms) > 0 {
			row.Snippet = descSnippetIfOnlyHere(hay, terms)
		}
		rows = append(rows, row)
	}

	total := len(rows)
	pages := (total + boardSearchPageSize - 1) / boardSearchPageSize
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	lo := (page - 1) * boardSearchPageSize
	hi := lo + boardSearchPageSize
	if hi > total {
		hi = total
	}
	pageRows := rows[lo:hi]

	params := url.Values{}
	setIf := func(k, v string) {
		if v != "" {
			params.Set(k, v)
		}
	}
	setIf("q", q)
	setIf("status", status)
	setIf("type", wtype)
	setIf("who", assignee)
	setIf("project", project)
	setIf("from", from)
	setIf("to", to)
	if m := strings.TrimSpace(c.QueryParam("mine")); m != "" {
		params.Set("mine", m)
	}
	pageHref := func(p int) string {
		v := url.Values{}
		for k, vs := range params {
			v[k] = vs
		}
		if p > 1 {
			v.Set("page", strconv.Itoa(p))
		}
		return "/workboard/search?" + v.Encode()
	}
	mineKeep := url.Values{}
	for k, vs := range params {
		mineKeep[k] = vs
	}
	mineKeep.Del("mine")
	mineKeep.Set("mine", "1")
	allKeep := url.Values{}
	for k, vs := range params {
		allKeep[k] = vs
	}
	allKeep.Set("mine", "0")
	backKeep := url.Values{}
	if q != "" {
		backKeep.Set("q", q)
	}
	data := map[string]interface{}{
		"Title": "업무 검색", "Active": NavWorkBoard,
		"Q": q, "Terms": terms, "Rows": pageRows, "Total": total,
		"Page": page, "Pages": pages, "PageSize": boardSearchPageSize,
		"PrevHref": pageHref(page - 1), "NextHref": pageHref(page + 1),
		"Status": status, "Type": wtype, "Who": assignee, "Project": project, "From": from, "To": to,
		"ProjectOptions": projectOptionList(projOrder, projOpts), "WhoOptions": whoOrder,
		"ScopeAll": scope.ScopeAll, "ShowScopeToggle": scope.ShowToggle,
		"MineHref": "/workboard/search?" + mineKeep.Encode(), "AllHref": "/workboard/search?" + allKeep.Encode(),
		"BoardHref": boardModeURL(boardDisplaySchedule, boardRangeMonth, today, backKeep),
		"Capped":    len(tasks) >= repository.TaskSearchScanMax,
		"MineParam": c.QueryParam("mine"),
	}
	return c.Render(http.StatusOK, "workboard/search.html", data)
}

type projectOption struct{ ID, Name string }

func projectOptionList(order []string, names map[string]string) []projectOption {
	out := make([]projectOption, 0, len(order))
	for _, id := range order {
		out = append(out, projectOption{ID: id, Name: names[id]})
	}
	return out
}

// searchNamesOf 감추지 않은 담당·참여자 이름.
func searchNamesOf(it boardItem) []string {
	if it.AssigneeReassign {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	add(it.Task.Assignee)
	for _, m := range it.Members {
		add(m.Assignee)
	}
	return out
}

func searchHasName(it boardItem, name string) bool {
	for _, n := range searchNamesOf(it) {
		if n == name {
			return true
		}
	}
	return false
}

func searchStatusOK(it boardItem, status string) bool {
	st := strings.TrimSpace(it.Task.Status)
	switch status {
	case "open":
		return st != model.WBTaskComplete && st != model.WBTaskCancelled
	case "done":
		return st == model.WBTaskComplete
	case "delayed":
		return it.Overdue
	case "hold":
		return st == model.WBTaskHold
	}
	return true
}

// descSnippetIfOnlyHere 내용(메모)에서 일치했을 때만 일부 문장을 보여 준다. 제목·기관 등에서 이미 보이면 생략.
func descSnippetIfOnlyHere(hay repository.TaskSearchHay, terms []string) string {
	rest := hay
	rest.Description = ""
	if repository.MatchTaskTerms(rest, terms) {
		return ""
	}
	return repository.TaskSearchSnippet(hay.Description, terms, 30)
}

// searchHighlight 일치한 부분을 굵게(<strong>) 표시한다. 본문은 HTML 이스케이프한다.
func searchHighlight(text string, terms []string) template.HTML {
	var parts []string
	for _, t := range terms {
		if t != "" && !repository.IsChoTerm(t) {
			parts = append(parts, regexp.QuoteMeta(t))
		}
	}
	if len(parts) == 0 || text == "" {
		return template.HTML(html.EscapeString(text))
	}
	re, err := regexp.Compile("(?i)" + strings.Join(parts, "|"))
	if err != nil {
		return template.HTML(html.EscapeString(text))
	}
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		if m[0] == m[1] {
			continue
		}
		b.WriteString(html.EscapeString(text[last:m[0]]))
		b.WriteString(`<strong class="font-extrabold text-ink">`)
		b.WriteString(html.EscapeString(text[m[0]:m[1]]))
		b.WriteString(`</strong>`)
		last = m[1]
	}
	b.WriteString(html.EscapeString(text[last:]))
	return template.HTML(b.String())
}
