package handler

import (
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
	"customer-support/internal/service"
)

type RegisterKanbanColumn = model.KanbanColumn
type RegisterKanbanCard = model.KanbanCard

var registerPlanKanbanOrder = []string{
	model.WorkBucketUnplanned,
	model.WorkBucketToday,
	model.WorkBucketInProgress,
	model.WorkBucketDelayed,
	model.WorkBucketCompletedToday,
}

func (h *WorkboardHandler) loadRegisterKanban(date, assigneeFilter, orgID string) ([]RegisterKanbanColumn, int, error) {
	today := time.Now().Format(dateLayout)
	all, err := h.collectRegisterKanbanItems(date, assigneeFilter, orgID)
	if err != nil {
		return nil, 0, err
	}
	cols, total := h.mapRegisterKanban(all, date, today, assigneeFilter)
	return cols, total, nil
}

func (h *WorkboardHandler) collectRegisterKanbanItems(date, assigneeFilter, orgID string) ([]model.WorkListItem, error) {
	if h.workBoard == nil {
		return nil, nil
	}
	var mineKeys []string
	if strings.TrimSpace(assigneeFilter) != "" {
		mineKeys = []string{assigneeFilter}
	}

	completed, err := h.workBoard.ListBucketOnForOrg(model.WorkBucketCompletedToday, date, "", mineKeys, 0, orgID)
	if err != nil {
		return nil, err
	}
	progress, err := h.workBoard.ListBucketOnForOrg(model.WorkBucketInProgress, date, "", mineKeys, 0, orgID)
	if err != nil {
		return nil, err
	}
	delayed, err := h.workBoard.ListBucketOnForOrg(model.WorkBucketDelayed, date, "", mineKeys, 0, orgID)
	if err != nil {
		return nil, err
	}
	todayItems, err := h.workBoard.ListBucketOnForOrg(model.WorkBucketToday, date, "", mineKeys, 0, orgID)
	if err != nil {
		return nil, err
	}
	unplanned, _, err := h.workBoard.ListUnplannedForOrg("", mineKeys, "", orgID)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var all []model.WorkListItem
	all = appendUniqueKanban(all, completed, seen)
	for _, u := range unplanned {
		if !u.NeedPlanKind() {
			continue
		}
		it := u.WorkListItem
		it.NeedPlan = true
		all = appendUniqueKanban(all, []model.WorkListItem{it}, seen)
	}
	all = appendUniqueKanban(all, progress, seen)
	all = appendUniqueKanban(all, delayed, seen)
	all = appendUniqueKanban(all, todayItems, seen)
	all = appendUniqueKanban(all, h.assignKanbanItems(date, orgID), seen) // 95-225 수락한 배정 카드
	return all, nil
}

func (h *WorkboardHandler) mapRegisterKanban(all []model.WorkListItem, date, today, assigneeFilter string) ([]RegisterKanbanColumn, int) {
	var mapped []model.WorkListItem
	for i := range all {
		it := all[i]
		if !it.ApplyPlanKanbanMapping(date) {
			continue
		}
		if !kanbanKeepForAssignee(it, assigneeFilter) {
			continue
		}
		mapped = append(mapped, it)
	}
	return h.columnsFromMappedKanban(mapped, date, today)
}

// kanbanKeepForAssignee 95-222: 담당자 필터. 수집 질의가 이미 일정표와 같은 규칙(담당자·업무 멤버)으로 걸렀으므로
// 여기서는 대표 담당 이름만 인정하지 않는다. 95-215 규칙 O 로 담당이 비워진(재배정 필요) 카드는 특정인 칸반에서 뺀다.
func kanbanKeepForAssignee(it model.WorkListItem, filter string) bool {
	if strings.TrimSpace(filter) == "" {
		return true
	}
	if strings.TrimSpace(it.Assignee) == strings.TrimSpace(filter) {
		return true
	}
	return !it.AssigneeReassign
}

func (h *WorkboardHandler) columnsFromMappedKanban(mapped []model.WorkListItem, date, today string) ([]RegisterKanbanColumn, int) {
	by := map[string][]model.KanbanCard{}
	for _, key := range registerPlanKanbanOrder {
		by[key] = nil
	}
	total := 0
	for i := range mapped {
		it := mapped[i]
		if it.Bucket == "" {
			continue
		}
		by[it.Bucket] = append(by[it.Bucket], h.toRegisterKanbanCard(it))
		total++
	}
	cols := make([]model.KanbanColumn, 0, len(registerPlanKanbanOrder))
	for _, key := range registerPlanKanbanOrder {
		items := by[key]
		if items == nil {
			items = []model.KanbanCard{}
		}
		cols = append(cols, model.KanbanColumn{
			Key:    key,
			Title:  model.PlanKanbanColumnTitle(key, date, today),
			Count:  len(items),
			Items:  items,
			Border: "border-slate-200",
		})
	}
	return cols, total
}

func (h *WorkboardHandler) loadBoardKanban(from, to, selected, assigneeFilter, orgID string) ([]RegisterKanbanColumn, int, error) {
	today := time.Now().Format(dateLayout)
	from = model.NormalizeAppDate(from)
	to = model.NormalizeAppDate(to)
	selected = model.NormalizeAppDate(selected)
	if from == "" {
		from = selected
	}
	if to == "" {
		to = from
	}
	if from == to {
		return h.loadRegisterKanban(from, assigneeFilter, orgID)
	}
	seen := map[string]bool{}
	var all []model.WorkListItem
	cur, err := time.ParseInLocation(dateLayout, from, time.Local)
	end, err2 := time.ParseInLocation(dateLayout, to, time.Local)
	if err != nil || err2 != nil {
		return h.loadRegisterKanban(selected, assigneeFilter, orgID)
	}
	for !cur.After(end) {
		items, e := h.collectRegisterKanbanItems(cur.Format(dateLayout), assigneeFilter, orgID)
		if e != nil {
			return nil, 0, e
		}
		all = appendUniqueKanban(all, items, seen)
		cur = cur.AddDate(0, 0, 1)
	}
	mapped := make([]model.WorkListItem, 0, len(all))
	for i := range all {
		it := all[i]
		d := boardKanbanMapDate(it, from, to, selected)
		if !it.ApplyPlanKanbanMapping(d) {
			continue
		}
		if !kanbanKeepForAssignee(it, assigneeFilter) {
			continue
		}
		mapped = append(mapped, it)
	}
	cols, total := h.columnsFromMappedKanban(mapped, selected, today)
	return cols, total, nil
}

func emptyRegisterKanban(date, today string) []RegisterKanbanColumn {
	cols := make([]RegisterKanbanColumn, 0, len(registerPlanKanbanOrder))
	for _, key := range registerPlanKanbanOrder {
		cols = append(cols, model.KanbanColumn{
			Key:    key,
			Title:  model.PlanKanbanColumnTitle(key, date, today),
			Items:  []model.KanbanCard{},
			Border: "border-slate-200",
		})
	}
	return cols
}

func appendUniqueKanban(dst []model.WorkListItem, src []model.WorkListItem, seen map[string]bool) []model.WorkListItem {
	for _, it := range src {
		k := model.WorkListItemKey(it)
		if k == ":" || seen[k] {
			continue
		}
		seen[k] = true
		dst = append(dst, it)
	}
	return dst
}

func (h *WorkboardHandler) toRegisterKanbanCard(it model.WorkListItem) model.KanbanCard {
	card := model.KanbanCardFromWork(it)
	card.Kind = planKanbanKind(it)
	card.ItemKey = planKanbanItemKey(it)
	card.Urgent = model.WorkItemUrgent(it.Urgency)
	card.Grouped = strings.TrimSpace(it.ReceiptGroupID) != ""
	card.ActionHref, card.EditHref = planKanbanHrefs(it)
	if t := h.planKanbanWorkTask(it); t != nil {
		wb := taskCardFromWork(*t)
		if h != nil {
			wb = h.taskCard(*t)
		}
		if href := wb.DetailHref(); href != "" {
			card.ActionHref = href
		}
		if href := wb.EditHref(); href != "" {
			card.EditHref = href
		}
		if card.LeftStyle == "" || strings.TrimSpace(it.ProductType) == "" {
			if pt := wb.ProductType; pt != "" {
				card.LeftStyle = model.WorkCardColorStyle(it.Assignee, pt, it.Prefix)
			}
		}
	}
	return card
}

func planKanbanKind(it model.WorkListItem) string {
	switch {
	case strings.HasPrefix(it.Href, "/as/work/"):
		return "wi"
	case it.Prefix == model.WorkPrefixAS || strings.HasPrefix(it.Href, "/as/"):
		return model.WBSourceAS
	case it.Prefix == model.WorkPrefixMaintenance:
		return model.WBSourceMaintenance
	case strings.HasPrefix(it.Href, "/workboard/tasks/"):
		return "task"
	default:
		return "task"
	}
}

func planKanbanItemKey(it model.WorkListItem) string {
	switch {
	case strings.Contains(it.Href, "/as/work/"):
		return "wi:" + it.RefID
	case strings.HasPrefix(it.Href, "/as/"):
		return "as:" + it.RefID
	case strings.HasPrefix(it.Href, "/workboard/tasks/"):
		return "task:" + it.RefID
	case it.Prefix == model.WorkPrefixMaintenance:
		return "mnt:" + it.RefID
	default:
		return "gen:" + it.RefID
	}
}

func planKanbanHrefs(it model.WorkListItem) (action, edit string) {
	switch {
	case strings.HasPrefix(it.Href, "/as/") && !strings.Contains(it.Href, "/work/"):
		return asOpenHref(it.RefID), ""
	case it.Prefix == model.WorkPrefixMaintenance:
		return "/maintenance/visits/" + it.RefID + "/action", ""
	case strings.HasPrefix(it.Href, "/workboard/tasks/"):
		href := it.Href
		if it.Prefix == model.WBWorkProjectWork || strings.Contains(it.Href, "project_work") {
			if !strings.HasSuffix(href, "/action") {
				href = strings.TrimSuffix(href, "/edit") + "/action"
			}
		}
		return href, strings.TrimSuffix(it.Href, "/action") + "/edit"
	default:
		return it.Href, ""
	}
}

func (h *WorkboardHandler) planKanbanWorkTask(it model.WorkListItem) *model.WorkTask {
	if h == nil || h.repo == nil {
		return nil
	}
	if strings.HasPrefix(it.Href, "/workboard/tasks/") {
		t, _ := h.repo.GetTask(it.RefID)
		return t
	}
	switch it.Prefix {
	case model.WorkPrefixAS:
		t, _ := h.repo.GetTaskBySource(model.WBSourceAS, it.RefID)
		return t
	case model.WorkPrefixMaintenance:
		t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, it.RefID)
		return t
	}
	return nil
}

// RegisterKanbanMove 일일 업무 등록 칸반 드래그. §7.8.5
func (h *WorkboardHandler) RegisterKanbanMove(c echo.Context) error {
	if !canWriteWorkboard(c) {
		return echo.ErrForbidden
	}
	date := model.NormalizeAppDate(c.FormValue("date"))
	if date == "" {
		date = time.Now().Format(dateLayout)
	}
	if !h.canEditRegisterDate(c, date) {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=past"))
	}
	from := strings.TrimSpace(c.FormValue("from"))
	to := strings.TrimSpace(c.FormValue("to"))
	key := strings.TrimSpace(c.FormValue("item_key"))
	if key == "" || to == "" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=place"))
	}
	if to == model.WorkBucketUnplanned {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=kanban_unplanned"))
	}
	if from == to {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, ""))
	}
	if from == model.WorkBucketCompletedToday && strings.TrimSpace(c.FormValue("confirm_reopen")) != "1" {
		return c.Redirect(http.StatusSeeOther, redirectBack(c, "err=kanban_reopen"))
	}

	assignee := strings.TrimSpace(c.FormValue("assignee"))
	note := strings.TrimSpace(c.FormValue("complete_note"))
	if err := h.denyKanbanKeyOtherOrg(c, key); err != nil {
		return err
	}
	if err := h.applyRegisterKanbanMove(c, key, from, to, date, assignee, note); err != nil {
		if km, ok := err.(*kanbanMoveError); ok {
			code := km.code
			if code == "complete_note" {
				code = "kanban_complete"
			}
			if code == "assignee" {
				code = "kanban_assignee"
			}
			if code == "place" {
				code = "place"
			}
			return c.Redirect(http.StatusSeeOther, redirectBack(c, "err="+code))
		}
		return err
	}
	return c.Redirect(http.StatusSeeOther, redirectBack(c, "ok=kanban"))
}

func (h *WorkboardHandler) applyRegisterKanbanMove(c echo.Context, key, from, to, date, assignee, note string) error {
	err := service.ApplyKanbanMove(handlerKanbanOps{h: h, c: c}, service.KanbanMove{
		Key: key, From: from, To: to, Date: date, Assignee: assignee, Note: note,
		Org: assignableOrgID(c), ConfirmReopen: strings.TrimSpace(c.FormValue("confirm_reopen")) == "1",
	})
	if km, ok := err.(*service.KanbanMoveError); ok {
		return errKanban(km.Code)
	}
	return err
}

type handlerKanbanOps struct {
	h *WorkboardHandler
	c echo.Context
}

func (o handlerKanbanOps) CurrentAssignee(key string) string {
	return o.h.kanbanCurrentAssignee(key)
}

// 95-284: 담당자가 다른 조직 사람이면 400 대신 소속·수행 조직 선택 화면 안내(409)로 막는다(저장하지 않는다).
func (o handlerKanbanOps) CheckAssignee(key, org, assignee, current string) error {
	kind, id := splitKanbanKey(key)
	dk := ""
	switch kind {
	case "as":
		dk = repository.OrgDecisionAS
	case "task":
		dk = repository.OrgDecisionTask
	}
	return checkAssigneeOrDecide(o.h.userRepo, dk, id, org, assignee, "", current)
}

func (o handlerKanbanOps) AssignDate(org, key, date, assignee string, start bool) error {
	return o.h.kanbanAssignDate(org, key, date, assignee, start)
}

func (o handlerKanbanOps) SetProgress(key string, start bool) error {
	return o.h.kanbanSetProgress(key, start)
}

func (o handlerKanbanOps) Complete(key, date, note string) error {
	return o.h.kanbanComplete(o.c, key, date, note)
}

func (o handlerKanbanOps) Reopen(key, to, date, assignee string) error {
	return o.h.kanbanReopen(key, to, date, assignee)
}

func errKanban(code string) error {
	return &kanbanMoveError{code: code}
}

type kanbanMoveError struct{ code string }

func (e *kanbanMoveError) Error() string { return e.code }

func (h *WorkboardHandler) kanbanApplyOpenMove(org, key, from, to, date, assignee string) error {
	switch {
	case from == model.WorkBucketUnplanned && to == model.WorkBucketToday:
		return h.kanbanAssignDate(org, key, date, assignee, false)
	case from == model.WorkBucketUnplanned && to == model.WorkBucketInProgress:
		return h.kanbanAssignDate(org, key, date, assignee, true)
	case from == model.WorkBucketDelayed && to == model.WorkBucketToday:
		return h.kanbanAssignDate(org, key, date, assignee, false)
	case from == model.WorkBucketToday && to == model.WorkBucketInProgress:
		return h.kanbanSetProgress(key, true)
	case from == model.WorkBucketDelayed && to == model.WorkBucketInProgress:
		return h.kanbanSetProgress(key, true)
	case from == model.WorkBucketInProgress && to == model.WorkBucketToday:
		return h.kanbanSetProgress(key, false)
	default:
		// 같은 열 계열의 날짜·상태만 맞춘다
		if to == model.WorkBucketToday {
			return h.kanbanAssignDate(org, key, date, assignee, false)
		}
		if to == model.WorkBucketInProgress {
			if err := h.kanbanAssignDate(org, key, date, assignee, false); err != nil {
				return err
			}
			return h.kanbanSetProgress(key, true)
		}
		return errKanban("place")
	}
}

func (h *WorkboardHandler) kanbanAssignDate(org, key, date, assignee string, start bool) error {
	if h.workBoard != nil {
		_ = h.workBoard.AssignUnplannedDate(key, date, assignee, h.assigneeUserID(org, assignee))
	}
	if err := h.kanbanForceDate(org, key, date, assignee); err != nil {
		return err
	}
	if start {
		return h.kanbanSetProgress(key, true)
	}
	return nil
}

func (h *WorkboardHandler) kanbanForceDate(org, key, date, assignee string) error {
	kind, id := splitKanbanKey(key)
	switch kind {
	case "as":
		if h.asRepo == nil {
			return errKanban("place")
		}
		if assignee != "" {
			if as, err := h.asRepo.GetByID(repository.OrgAll, id); err == nil && as != nil && strings.TrimSpace(as.AssignedTo) == "" {
				as.AssignedTo = assignee
				as.AssignedUserID = h.assigneeUserID(org, assignee)
				_ = h.asRepo.Update(as)
			}
		}
		if err := h.asRepo.UpdateVisitScheduledDate(id, date, true); err != nil {
			return err
		}
		h.syncASPlannedFromKanban(id)
		return nil
	case "mnt":
		if h.mntRepo != nil {
			if err := h.mntRepo.SetVisitDate(id, date); err != nil {
				return err
			}
		}
		h.syncVisitDateFromTask(model.WBSourceMaintenance, id, date)
		if t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, id); t != nil {
			t.DueDate = date
			t.WorkDate = date
			if assignee != "" && strings.TrimSpace(t.Assignee) == "" {
				t.Assignee = assignee
			}
			return h.updateTaskLogged(t)
		}
		return nil
	case "task":
		t, err := h.repo.GetTask(id)
		if err != nil || t == nil {
			return echo.ErrNotFound
		}
		t.DueDate = date
		t.WorkDate = date
		if assignee != "" && strings.TrimSpace(t.Assignee) == "" {
			t.Assignee = assignee
		}
		return h.updateTaskLogged(t)
	case "wi":
		if h.workBoard != nil {
			return h.workBoard.AssignUnplannedDate(key, date, assignee, h.assigneeUserID(org, assignee))
		}
		return nil
	default:
		return nil
	}
}

func (h *WorkboardHandler) syncASPlannedFromKanban(asID string) {
	if h.repo == nil || h.asRepo == nil || strings.TrimSpace(asID) == "" {
		return
	}
	as, err := h.asRepo.GetByID(repository.OrgAll, asID)
	if err != nil || as == nil {
		return
	}
	_ = h.repo.SyncASDailyTask(as)
}

func (h *WorkboardHandler) kanbanSetProgress(key string, start bool) error {
	kind, id := splitKanbanKey(key)
	status := model.WBTaskWaiting
	if start {
		status = model.WBTaskInProgress
	}
	switch kind {
	case "as":
		if h.asRepo == nil {
			return errKanban("place")
		}
		as, err := h.asRepo.GetByID(repository.OrgAll, id)
		if err != nil || as == nil {
			return echo.ErrNotFound
		}
		if start {
			as.Status = model.WBTaskInProgress
			if as.StartDatetime == nil || as.StartDatetime.IsZero() {
				now := time.Now()
				as.StartDatetime = &now
			}
		} else if as.Status == model.WBTaskInProgress {
			as.Status = "assigned"
		}
		return h.asRepo.Update(as)
	case "task":
		t, err := h.repo.GetTask(id)
		if err != nil || t == nil {
			return echo.ErrNotFound
		}
		t.Status = status
		return h.updateTaskLogged(t)
	case "mnt":
		if t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, id); t != nil {
			t.Status = status
			return h.updateTaskLogged(t)
		}
		return nil
	default:
		if t, _ := h.repo.GetTask(id); t != nil {
			t.Status = status
			return h.updateTaskLogged(t)
		}
		return nil
	}
}

func (h *WorkboardHandler) kanbanComplete(c echo.Context, key, date, note string) error {
	kind, id := splitKanbanKey(key)
	switch kind {
	case "as":
		if h.asRepo == nil {
			return errKanban("place")
		}
		as, err := h.asRepo.GetByID(repository.OrgAll, id)
		if err != nil || as == nil {
			return echo.ErrNotFound
		}
		as.Status = "completed"
		as.ActionTaken = note
		now := time.Now()
		as.CompleteDatetime = &now
		return h.asRepo.Update(as)
	case "mnt":
		if h.mntRepo == nil {
			return errKanban("place")
		}
		if err := h.mntRepo.SetVisitCompleted(id, true, date); err != nil {
			return err
		}
		if t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, id); t != nil {
			t.Status = model.WBTaskComplete
			t.CompleteNote = note
			t.CompleteDate = date
			t.Progress = 100
			return h.updateTaskLogged(t)
		}
		return nil
	case "task":
		t, err := h.repo.GetTask(id)
		if err != nil || t == nil {
			return echo.ErrNotFound
		}
		t.Status = model.WBTaskComplete
		t.CompleteNote = note
		t.CompleteDate = date
		t.Progress = 100
		if model.IsAdminGTDTask(*t) {
			openReq, unconf, _ := h.repo.AdminCompleteBlockers(t.TaskID)
			if code := model.AdminGTDErr(t.Status, t.HoldReason, t.ReviewDate, t.CancelReason,
				t.WaitParty, t.WaitRequest, t.ReplyDueDate, t.NextCheckDate, t.CompleteNote,
				openReq, unconf, false, false, ""); code != "" {
				return errKanban("complete_note")
			}
		}
		if err := h.updateTaskLogged(t); err != nil {
			return err
		}
		_ = h.repo.SyncSitesOnProjectWorkComplete(t, currentUserID(c))
		return nil
	default:
		return errKanban("place")
	}
}

func (h *WorkboardHandler) kanbanReopen(key, to, date, assignee string) error {
	kind, id := splitKanbanKey(key)
	switch kind {
	case "as":
		as, err := h.asRepo.GetByID(repository.OrgAll, id)
		if err != nil || as == nil {
			return echo.ErrNotFound
		}
		as.Status = model.WBTaskInProgress
		if to == model.WorkBucketToday {
			as.Status = "assigned"
		}
		as.CompleteDatetime = nil
		if date != "" {
			as.VisitScheduledDate = date
			as.ScheduleConfirmed = true
		}
		if assignee != "" {
			as.AssignedTo = assignee
		}
		return h.asRepo.Update(as)
	case "mnt":
		if h.mntRepo != nil {
			_ = h.mntRepo.SetVisitCompleted(id, false, "")
			if date != "" {
				if err := h.mntRepo.SetVisitDate(id, date); err != nil { // 95-285
					return err
				}
			}
		}
		if t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, id); t != nil {
			t.Status = model.WBTaskWaiting
			if to == model.WorkBucketInProgress {
				t.Status = model.WBTaskInProgress
			}
			t.CompleteNote = ""
			t.CompleteDate = ""
			t.Progress = 0
			if date != "" {
				t.DueDate = date
				if strings.TrimSpace(t.StartTime) == "" {
					t.WorkDate = date
				}
			}
			return h.updateTaskLogged(t)
		}
		return nil
	case "task":
		t, err := h.repo.GetTask(id)
		if err != nil || t == nil {
			return echo.ErrNotFound
		}
		t.Status = model.WBTaskWaiting
		if to == model.WorkBucketInProgress {
			t.Status = model.WBTaskInProgress
		}
		t.CompleteNote = ""
		t.CompleteDate = ""
		t.Progress = 0
		if date != "" {
			t.DueDate = date
			if strings.TrimSpace(t.StartTime) == "" {
				t.WorkDate = date
			}
		}
		if assignee != "" {
			t.Assignee = assignee
		}
		return h.updateTaskLogged(t)
	default:
		return errKanban("place")
	}
}

func (h *WorkboardHandler) kanbanCurrentAssignee(key string) string {
	kind, id := splitKanbanKey(key)
	switch kind {
	case "as":
		if h.asRepo != nil {
			if as, err := h.asRepo.GetByID(repository.OrgAll, id); err == nil && as != nil {
				return strings.TrimSpace(as.AssignedTo)
			}
		}
	case "mnt":
		if h.mntRepo != nil {
			if v, err := h.mntRepo.GetVisit(id); err == nil && v != nil {
				return strings.TrimSpace(v.Assignee)
			}
		}
	case "task":
		if t, _ := h.repo.GetTask(id); t != nil {
			return strings.TrimSpace(t.Assignee)
		}
	}
	return ""
}

func (h *WorkboardHandler) assigneeUserID(org, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || h.userRepo == nil {
		return ""
	}
	if u := h.userRepo.FindAssignable(org, name); u != nil {
		return u.UserID
	}
	return ""
}

func (h *WorkboardHandler) updateTaskLogged(t *model.WorkTask) error {
	if t == nil {
		return nil
	}
	return repository.TouchWorkTaskUpdate(h.repo, t)
}

func (h *WorkboardHandler) denyKanbanKeyOtherOrg(c echo.Context, key string) error {
	org := currentOrg(c)
	if org == "" || org == repository.OrgAll {
		return nil
	}
	kind, id := splitKanbanKey(key)
	switch kind {
	case "task":
		t, _ := h.repo.GetTask(id)
		return denyOtherOrgTask(c, t)
	case "as":
		if h.asRepo == nil {
			return echo.ErrNotFound
		}
		as, err := h.asRepo.GetByID(org, id)
		if err != nil || as == nil {
			return echo.ErrNotFound
		}
		return nil
	case "mnt":
		if t, _ := h.repo.GetTaskBySource(model.WBSourceMaintenance, id); t != nil {
			return denyOtherOrgTask(c, t)
		}
		return echo.ErrNotFound
	default:
		return nil
	}
}

func splitKanbanKey(key string) (kind, id string) {
	key = strings.TrimSpace(key)
	if i := strings.Index(key, ":"); i > 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}

// stampKanbanRegistrationAccess 95-191: 완료·취소 업무 카드의 「수정」은 등록정보를 고칠 수 있는 사용자(관리자급)에게만 보인다.
// 열린 업무 카드는 그대로 둔다.
func (h *WorkboardHandler) stampKanbanRegistrationAccess(c echo.Context, cols []RegisterKanbanColumn) {
	if h == nil || h.repo == nil {
		return
	}
	for i := range cols {
		if cols[i].Key != model.WorkBucketCompletedToday {
			continue
		}
		for j := range cols[i].Items {
			card := &cols[i].Items[j]
			if card.EditHref == "" || !strings.HasPrefix(card.EditHref, "/workboard/tasks/") {
				continue
			}
			t, _ := h.repo.GetTask(card.RefID)
			if t != nil && taskClosed(t) && !canEditRegistrationTask(c, t) {
				card.EditHref = ""
			}
		}
	}
}
