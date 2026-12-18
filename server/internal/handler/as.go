package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"customer-support/internal/model"
	"customer-support/internal/repository"
)

type ASHandler struct {
	db           *sql.DB
	repo         *repository.ASRepo
	processRepo  *repository.ASProcessRepo
	workRepo     *repository.ASWorkRepo
	wbRepo       *repository.WBRepo
	settingsRepo *repository.SettingsRepo
	unlockRepo   *repository.ASUnlockRepo
	customerRepo *repository.CustomerRepo
	assetRepo    *repository.AssetRepo
	contactRepo  *repository.ContactRepo
	codeRepo     *repository.CodeRepo
	userRepo     *repository.UserRepo
	relationRepo *repository.RelationRepo
	attachRepo   *repository.AttachmentRepo
	attach       *AttachmentHandler
	kwRepo       *repository.ASKeywordRepo
	notices      *assignNoticeHook
	maintRepo    *repository.MaintenanceRepo
	partsRepo    *repository.ASPartsUsedRepo
	itemRepo     *repository.SalesItemRepo
	groups       *repository.WorkGroupRepo
	setRepo      *repository.ASActionSetRepo

	reportTemplateBytes []byte
	reportTemplatePath  string
	reportDocxBytes     []byte
	reportDocxPath      string
}

func (h *ASHandler) asInScope(c echo.Context, id string) (*model.ASReceipt, error) {
	if h == nil || h.repo == nil {
		return nil, echo.ErrNotFound
	}
	as, err := h.repo.GetByID(scopeOrgForRead(c), strings.TrimSpace(id))
	if err != nil || as == nil {
		return nil, echo.ErrNotFound
	}
	if err := denyUnlessCanView(c, as); err != nil {
		return nil, err
	}
	return as, nil
}

func (h *ASHandler) asWritable(c echo.Context, id string) (*model.ASReceipt, error) {
	as, err := h.asInScope(c, id)
	if err != nil {
		return nil, err
	}
	if !CanWriteOrg(c, as.OrgID) {
		return nil, echo.ErrForbidden
	}
	return as, nil
}

func (h *ASHandler) List(c echo.Context) error {
	status := c.QueryParam("status")
	search := c.QueryParam("search")
	page, _ := strconv.Atoi(c.QueryParam("page"))
	if page < 1 {
		page = 1
	}

	role := currentRole(c)
	uid := currentUserID(c)
	keys := assigneeKeys(c)

	// 기술담당: 기본 내 배정. mine=0 이면 전체 보기
	// assignee / assignee_name 이 있으면 해당 담당자로 필터 (대시보드 담당자별 링크)
	mineParam := c.QueryParam("mine")
	assigneeID := strings.TrimSpace(c.QueryParam("assignee"))
	assigneeName := strings.TrimSpace(c.QueryParam("assignee_name"))
	mine := false
	if assigneeID != "" || assigneeName != "" {
		mine = true
	} else if role == "tech" {
		mine = mineParam != "0"
	} else if mineParam == "1" {
		mine = true
	}

	sort, dir := parseASSort(c)

	var mineUserID string
	var mineKeys []string
	if mine {
		if assigneeID != "" {
			mineUserID = assigneeID
			if u, _ := h.userRepo.GetByID(assigneeID); u != nil {
				mineKeys = []string{u.FullName, u.Username}
			}
		} else if assigneeName != "" {
			mineKeys = []string{assigneeName}
		} else {
			mineUserID = uid
			mineKeys = keys
		}
	}

	if model.ParseDisplay(c.QueryParam("display"), c.QueryParam("view")) == "kanban" {
		return h.renderASKanban(c, status, search, mineUserID, mineKeys, mine, role, sort, dir, assigneeID, assigneeName)
	}

	items, total, err := h.repo.ListFiltered(currentOrg(c), status, search, mineUserID, mineKeys, sort, dir, page, 20)
	if err != nil {
		return err
	}
	if mine && !viewGroupInclude(c) {
		var mineOnly []model.ASListItem
		for _, it := range items {
			if strings.TrimSpace(it.WorkGroupID) != "" {
				continue
			}
			mineOnly = append(mineOnly, it)
		}
		items = mineOnly
		total = len(items)
	}

	if len(items) > 0 {
		ids := make([]string, len(items))
		for i := range items {
			ids[i] = items[i].ASID
		}
		if h.workRepo != nil {
			if byAS, err := h.workRepo.ListByASIDs(ids); err == nil {
				for i := range items {
					items[i].WorkChildren = byAS[items[i].ASID]
				}
			}
		}
		if h.attachRepo != nil {
			if counts, err := h.attachRepo.CountReceiptPhotosByIDs(ids); err == nil {
				for i := range items {
					items[i].PhotoCount = counts[items[i].ASID]
				}
			}
		}
		if h.wbRepo != nil {
			if counts, err := h.wbRepo.CountASSplitTasks(ids); err == nil {
				for i := range items {
					items[i].SplitTaskCount = counts[items[i].ASID]
				}
			}
		}
	}

	totalPages := (total + 19) / 20
	mineQ := ""
	if assigneeID == "" && assigneeName == "" {
		if mine {
			mineQ = "&mine=1"
		} else if role == "tech" {
			mineQ = "&mine=0"
		}
	}
	listBase := asListBaseQuery(status, search, sort, dir, mine, role)
	if assigneeID != "" {
		listBase.Set("assignee", assigneeID)
		listBase.Del("mine")
	}
	if assigneeName != "" {
		listBase.Set("assignee_name", assigneeName)
		listBase.Del("mine")
	}
	sortQ := asListQuerySuffix(listBase)

	statusLabel := status
	switch status {
	case "week_received":
		statusLabel = "주간접수"
	case "week_completed":
		statusLabel = "주간완료"
	case "week_in_progress":
		statusLabel = "주간진행중"
	case "visit_past":
		statusLabel = "예정일 경과"
	case "visit_done_open":
		statusLabel = "다음 일정 미정"
	case "visit_today":
		statusLabel = "오늘 방문"
	case "visit_upcoming":
		statusLabel = "예정(미도래)"
	case "transfer_overdue":
		statusLabel = "이관 지연(확인일 경과)"
	case "overdue":
		statusLabel = "접수 지연"
	}

	kanbanLink := cloneURLValues(listBase)
	kanbanLink.Set("display", "kanban")
	legacyLinks := applyASListLegacy(c, listBase, kanbanLink)
	active := NavAS
	if legacyLinks {
		active = NavASShowLegacy
	}

	h.markListCanDelete(c, items)
	return c.Render(http.StatusOK, "as/list.html", attachViewGroup(c, map[string]interface{}{
		"Title": "AS 관리", "Active": active,
		"Items": items, "Total": total,
		"Page": page, "TotalPages": totalPages,
		"Status": status, "Search": search,
		"Mine": mine, "MineQ": mineQ, "SortQ": sortQ, "ListPath": "/as", "Role": role,
		"Sort": sort, "Dir": dir,
		"SortLinks":   asListSortLinks("/as", listBase, sort, dir),
		"SortSelect":  sortSelectOptions(asListSortCols(), asSortHrefStrings(asListSortLinks("/as", listBase, sort, dir)), sort, dir),
		"PrevURL":     asPageURL("/as", listBase, page-1),
		"NextURL":     asPageURL("/as", listBase, page+1),
		"DisplayName": ctxString(c, "user_name"),
		"CanReceive":  canReceiveAS(c), "CanProcess": canProcessAS(c),
		"StatusLabel": statusLabel,
		"AssigneeID":  assigneeID, "AssigneeName": assigneeName,
		"IsHoldList":  status == "hold",
		"Display":     "list",
		"KanbanHref":  "/as?" + kanbanLink.Encode(),
		"ListHref":    "/as?" + listBase.Encode(),
		"LegacyLinks": legacyLinks,
	}))
}

func (h *ASHandler) renderASKanban(c echo.Context, status, search, mineUserID string, mineKeys []string, mine bool, role, sort, dir, assigneeID, assigneeName string) error {
	items, listTotal, err := h.repo.ListFiltered(currentOrg(c), status, search, mineUserID, mineKeys, sort, dir, 1, 2000)
	if err != nil {
		return err
	}
	board := model.FillASListKanban(model.ASListKanbanColumnDefs(), items)
	listBase := asListBaseQuery(status, search, sort, dir, mine, role)
	if assigneeID != "" {
		listBase.Set("assignee", assigneeID)
		listBase.Del("mine")
	}
	if assigneeName != "" {
		listBase.Set("assignee_name", assigneeName)
		listBase.Del("mine")
	}
	kanbanQ := cloneURLValues(listBase)
	kanbanQ.Set("display", "kanban")
	listQ := cloneURLValues(listBase)
	listQ.Del("display")
	listQ.Del("view")
	legacyLinks := applyASListLegacy(c, listBase, kanbanQ, listQ)
	active := NavAS
	if legacyLinks {
		active = NavASShowLegacy
	}
	return c.Render(http.StatusOK, "as/kanban.html", map[string]interface{}{
		"Title": "AS 관리", "Active": active,
		"KanbanColumns": board.Columns,
		"KanbanTotal":   board.Total,
		"KanbanDrag":    false,
		"KanbanDrop":    "",
		"KanbanHint":    "대기·진행중·검토·완료. 보류·이관은 진행중 열 뱃지. 한 카드는 한 열에만 있습니다.",
		"Total":         listTotal,
		"Search":        search, "Mine": mine, "Role": role,
		"Status":     status,
		"CanReceive": canReceiveAS(c), "CanProcess": canProcessAS(c),
		"ListHref":    "/as?" + listQ.Encode(),
		"KanbanHref":  "/as?" + kanbanQ.Encode(),
		"Display":     "kanban",
		"LegacyLinks": legacyLinks,
	})
}

func applyASListLegacy(c echo.Context, sets ...url.Values) bool {
	if c.QueryParam("legacy") != "1" {
		return false
	}
	for _, v := range sets {
		if v != nil {
			v.Set("legacy", "1")
		}
	}
	return true
}

// Kanban /as/kanban — /as?display=kanban 과 같다.
func (h *ASHandler) Kanban(c echo.Context) error {
	q := c.QueryParams()
	q.Set("display", "kanban")
	return c.Redirect(http.StatusSeeOther, "/as?"+q.Encode())
}

func parseASSort(c echo.Context) (sort, dir string) {
	sort = strings.TrimSpace(c.QueryParam("sort"))
	dir = strings.TrimSpace(c.QueryParam("dir"))
	if dir != "asc" && dir != "desc" {
		dir = "desc"
	}
	switch sort {
	case "org_name", "days", "as_number", "status", "assigned", "receipt", "visit":
	default:
		sort = "receipt"
	}
	return sort, dir
}

func asListBaseQuery(status, search, sort, dir string, mine bool, role string) url.Values {
	v := url.Values{}
	if status != "" {
		v.Set("status", status)
	}
	if search != "" {
		v.Set("search", search)
	}
	if sort == "" {
		sort = "receipt"
	}
	if dir == "" {
		dir = "desc"
	}
	if sort != "receipt" || dir != "desc" {
		v.Set("sort", sort)
		v.Set("dir", dir)
	}
	if role == "tech" {
		if mine {
			v.Set("mine", "1")
		} else {
			v.Set("mine", "0")
		}
	}
	return v
}

func asListQuerySuffix(v url.Values) string {
	if s := v.Encode(); s != "" {
		return "&" + s
	}
	return ""
}

// asPageURL 페이지 링크를 template.URL로 반환 (html/template의 href URL 이스케이프 방지)
func asPageURL(path string, base url.Values, page int) template.URL {
	v := cloneURLValues(base)
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	} else {
		v.Del("page")
	}
	if enc := v.Encode(); enc != "" {
		return template.URL(path + "?" + enc)
	}
	return template.URL(path)
}

func asListSortLinks(path string, base url.Values, currentSort, currentDir string) map[string]template.URL {
	fields := []string{"receipt", "as_number", "org_name", "status", "assigned", "days", "visit"}
	links := make(map[string]template.URL, len(fields))
	for _, field := range fields {
		v := cloneURLValues(base)
		v.Set("sort", field)
		newDir := "desc"
		if field == "org_name" || field == "visit" {
			newDir = "asc"
		}
		if currentSort == field {
			if currentDir == "asc" {
				newDir = "desc"
			} else {
				newDir = "asc"
			}
		}
		v.Set("dir", newDir)
		v.Del("page")
		links[field] = template.URL(path + "?" + v.Encode())
	}
	return links
}

func asSortHrefStrings(links map[string]template.URL) map[string]string {
	out := make(map[string]string, len(links))
	for k, v := range links {
		out[k] = string(v)
	}
	return out
}

func cloneURLValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vals := range v {
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

func asStatsListBaseQuery(status, sort, dir string) url.Values {
	v := url.Values{}
	if status != "" && status != "in_progress" {
		v.Set("status", status)
	}
	if sort == "" {
		sort = "receipt"
	}
	if dir == "" {
		dir = "desc"
	}
	if sort != "receipt" || dir != "desc" {
		v.Set("sort", sort)
		v.Set("dir", dir)
	}
	return v
}

type asEqRowVM struct {
	AssetID, Symptom, UrgencyReason, UrgencyNote, VisitDate string
	AssignedCode, AssignedCustom, WorkGroupID               string
	AssigneeErr                                             bool
}

func eqVMFromReceipt(as *model.ASReceipt) asEqRowVM {
	if as == nil {
		return asEqRowVM{}
	}
	vm := asEqRowVM{
		AssetID: as.AssetID, Symptom: as.Symptom,
		UrgencyReason: as.UrgencyReason, UrgencyNote: as.UrgencyReasonNote,
		VisitDate: as.VisitScheduledDate, WorkGroupID: strings.TrimSpace(as.WorkGroupID),
	}
	if uid := strings.TrimSpace(as.AssignedUserID); uid != "" {
		vm.AssignedCode = uid
	} else if n := strings.TrimSpace(as.AssignedTo); n != "" {
		if vm.WorkGroupID == "" || n != strings.TrimSpace(as.WorkGroupName) {
			vm.AssignedCode = "custom"
			vm.AssignedCustom = n
		}
	}
	return vm
}

func defaultEqRows(as *model.ASReceipt) []asEqRowVM {
	return []asEqRowVM{eqVMFromReceipt(as)}
}

func eqRowsFromReceipts(rows []*model.ASReceipt, miss int) []asEqRowVM {
	out := make([]asEqRowVM, 0, len(rows))
	for i, as := range rows {
		vm := eqVMFromReceipt(as)
		if miss >= 0 && i == miss {
			vm.AssigneeErr = true
		}
		out = append(out, vm)
	}
	if len(out) == 0 {
		out = []asEqRowVM{{}}
	}
	return out
}

func postedReceiptPhotos(c echo.Context) bool {
	_ = c.Request().ParseMultipartForm(32 << 20)
	if mf := c.Request().MultipartForm; mf != nil && len(mf.File["receipt_photo"]) > 0 {
		return true
	}
	return false
}

func (h *ASHandler) New(c echo.Context) error {
	if !canReceiveAS(c) {
		return echo.ErrForbidden
	}
	now := time.Now()
	as := &model.ASReceipt{
		Urgency: "normal", Priority: "normal", Status: "received",
		UrgencyReason:   model.UrgencyReasonNone,
		ReceivedBy:      ctxString(c, "user_name"),
		ReceiptDatetime: now,
		OrgID:           currentOrg(c),
	}
	applySupportAssigneeDefault(c, as)
	if cid := c.QueryParam("customer_id"); cid != "" {
		as.CustomerID = cid
	}
	if aid := c.QueryParam("asset_id"); aid != "" {
		as.AssetID = aid
	}
	return h.renderASNew(c, as, defaultEqRows(as), c.QueryParam("err"), http.StatusOK, false)
}

func (h *ASHandler) renderNewValidation(c echo.Context, base *model.ASReceipt, rows []*model.ASReceipt, errKey string, miss int) error {
	if c.Request().Header.Get("HX-Request") == "true" && errKey == errAssigneeRequired {
		return rejectAssigneeRequired(c, "/as/new")
	}
	return h.renderASNew(c, base, eqRowsFromReceipts(rows, miss), errKey, http.StatusUnprocessableEntity, postedReceiptPhotos(c))
}

func (h *ASHandler) renderASNew(c echo.Context, as *model.ASReceipt, eqRows []asEqRowVM, errKey string, status int, photoReselect bool) error {
	if as == nil {
		as = &model.ASReceipt{Urgency: "normal", Priority: "normal", Status: "received"}
	}
	if len(eqRows) == 0 {
		eqRows = defaultEqRows(as)
	}
	customers, _ := h.customerRepo.ListForReceipt()
	channels, _ := h.codeRepo.ActiveByGroup("receipt_channel")
	urgReasons := h.urgencyReasonCodes()
	assignees := listAssignableForPicker(h.userRepo, c)
	now := time.Now()
	if as.ReceiptDatetime.IsZero() {
		as.ReceiptDatetime = now
	}
	var assets []model.Asset
	var contacts []model.Contact
	var history []model.ASHistoryItem
	if as.CustomerID != "" {
		assets, _ = h.assetRepo.ListByCustomer(as.CustomerID)
		contacts, _ = h.contactRepo.ListByCustomer(as.CustomerID)
		history, _ = h.repo.ListPastHistory(as.CustomerID, "", 50)
	}
	sym := as.Symptom
	if strings.TrimSpace(sym) == "" && len(eqRows) > 0 {
		sym = eqRows[0].Symptom
	}
	focus := errKey == errAssigneeRequired || c.QueryParam("focus") == "assignee"
	for _, r := range eqRows {
		if r.AssigneeErr {
			focus = true
			break
		}
	}
	data := map[string]interface{}{
		"Title": "AS 접수", "Active": NavAS, "IsNew": true,
		"AS": as, "Customers": customers, "Assets": assets, "Contacts": contacts,
		"Channels": channels, "UrgencyReasons": urgReasons,
		"Assignees":        assignees,
		"WorkGroups":       h.visibleWorkGroups(c),
		"EqRows":           eqRows,
		"EmptyEq":          asEqRowVM{},
		"CustomersJSON":    receiptCustomersJSON(customers),
		"ReceiptLocal":     as.ReceiptDatetime.Format("2006-01-02T15:04"),
		"CanEditVisitDate": true,
		"History":          history,
		"CanReceive":       canReceiveAS(c),
		"CanSave":          canReceiveAS(c),
		"KeywordChecks":    h.keywordChecks("", model.KWFieldSymptom, sym),
		"KeywordField":     model.KWFieldSymptom,
		"ClassifyHint":     classifyHint(h.codeRepo),
		"Err":              errKey,
		"TodayLocal":       now.Format("2006-01-02"),
		"WorkerDefault":    asWorkerDefault(c, as),
		"AssigneeRequired": requiresAssigneeChoice(c),
		"FocusAssignee":    focus,
		"PhotoMemo":        c.FormValue("photo_memo"),
		"PhotoReselect":    photoReselect,
		"SubmitToken":      asFormSubmitToken(c),
	}
	if dup, ok := c.Get("as_dup").(*model.ASReceipt); ok && dup != nil {
		data["DupAS"] = dup
		data["DupSnippet"] = asSymptomSnippet(dup.Symptom)
	}
	return c.Render(status, "as/form.html", data)
}

func asFormSubmitToken(c echo.Context) string {
	if tok := strings.TrimSpace(c.FormValue("submit_token")); tok != "" {
		return tok
	}
	return newASSubmitToken()
}

func (h *ASHandler) visibleWorkGroups(c echo.Context) []model.WorkGroup {
	if h == nil || h.groups == nil {
		return nil
	}
	org := currentOrg(c)
	if org == "" || org == repository.OrgAll {
		org = workGroupActor(c).HomeOrg()
	}
	role := model.NormalizeRole(currentRole(c))
	admin := role == model.RoleOrgAdmin || role == model.RoleAdmin || role == model.RoleVisionAdmin
	items, err := h.groups.ListVisibleActiveForWork(org, currentUserID(c), admin)
	if err != nil {
		return nil
	}
	return items
}

func (h *ASHandler) groupMembersForAS(c echo.Context, as *model.ASReceipt) []model.WorkGroupPerson {
	if h == nil || h.groups == nil || as == nil || strings.TrimSpace(as.WorkGroupID) == "" {
		return nil
	}
	ms, _ := h.groups.MembersOn(as.WorkGroupID, "")
	return ms
}

func (h *ASHandler) distinctRequesterNames() ([]string, error) {
	if h.relationRepo == nil {
		return nil, nil
	}
	return h.relationRepo.DistinctCompanyNames()
}

func (h *ASHandler) parseReceiptForm(c echo.Context) *model.ASReceipt {
	requester := c.FormValue("requester_code")
	if requester == "custom" {
		requester = c.FormValue("requester_custom")
	} else if requester == "" {
		requester = c.FormValue("requester")
	}

	reqName := c.FormValue("requester_name_code")
	if reqName == "custom" {
		reqName = c.FormValue("requester_name_custom")
	} else if reqName == "" {
		reqName = c.FormValue("requester_name")
	}

	assignedCode := c.FormValue("assigned_to_code")
	assignedName := ""
	assignedUID := ""
	if strings.TrimSpace(c.FormValue("assignee_multi")) == "1" {
		if sel, err := ParseSelection(c, h.pickerDeps(), PickerSpec{AllowGroups: true, AllowExternal: true}); err == nil && !sel.Empty() {
			assignedName, assignedUID = sel.PrimaryName, sel.PrimaryUserID
		}
	}
	if assignedName == "" {
		if assignedCode == "custom" {
			assignedName = strings.TrimSpace(c.FormValue("assigned_to_custom"))
		} else if assignedCode != "" {
			if u, _ := h.userRepo.GetByID(assignedCode); u != nil {
				assignedUID = u.UserID
				assignedName = pickerDisplayName(*u)
			} else if n := resolvePersonLabel(h.userRepo, assignedCode, ""); n != "" {
				assignedUID = assignedCode
				assignedName = n
			} else {
				assignedName = pickerPersonLabel(assignedCode)
			}
		} else if v := c.FormValue("assigned_to"); v != "" {
			assignedName = v
		}
	}

	as := &model.ASReceipt{
		CustomerID:         c.FormValue("customer_id"),
		AssetID:            c.FormValue("asset_id"),
		ReceiptChannel:     c.FormValue("receipt_channel"),
		Requester:          requester,
		Symptom:            c.FormValue("symptom"),
		Urgency:            c.FormValue("urgency"),
		Priority:           c.FormValue("priority"),
		RequesterType:      c.FormValue("requester_type"),
		RequesterName:      reqName,
		AssignedTo:         assignedName,
		AssignedUserID:     assignedUID,
		ReceivedBy:         strings.TrimSpace(c.FormValue("received_by")),
		VisitScheduledDate: normalizeVisitDate(c.FormValue("visit_scheduled_date")),
		ConfirmContact:     strings.TrimSpace(c.FormValue("confirm_contact")),
		UrgencyReason:      strings.TrimSpace(c.FormValue("urgency_reason")),
		UrgencyReasonNote:  strings.TrimSpace(c.FormValue("urgency_reason_note")),
		OrgID:              currentOrg(c),
		ProjectID:          strings.TrimSpace(c.FormValue("project_id")), // 95-229 접수 화면에서 고른 사업
	}
	if as.ReceivedBy == "" {
		as.ReceivedBy = ctxString(c, "user_name")
	}
	if dt := c.FormValue("receipt_datetime"); dt != "" {
		if t, ok := parseFormDatetime(dt); ok {
			as.ReceiptDatetime = t
		}
	}
	if gid := strings.TrimSpace(c.FormValue("work_group_id")); gid != "" {
		as.WorkGroupID = gid
		if h.groups != nil {
			if g, _ := h.groups.Get(gid); g != nil {
				as.WorkGroupName = g.Name
				if strings.TrimSpace(as.AssignedTo) == "" {
					as.AssignedTo = g.Name
				}
			}
		}
	}
	applyReceiptDerivedFields(as)
	return as
}

func applyReceiptDerivedFields(as *model.ASReceipt) {
	if as.Priority == "" {
		as.Priority = "normal"
	}
	if strings.TrimSpace(as.UrgencyReason) != "" {
		as.Urgency = model.UrgencyFromReason(as.UrgencyReason)
	} else if as.Urgency == "" {
		as.UrgencyReason = model.UrgencyReasonNone
		as.Urgency = "normal"
	}
	as.ScheduleConfirmed = model.SyncScheduleConfirmed(as.VisitScheduledDate)
}

func (h *ASHandler) urgencyReasonCodes() []model.Code {
	if h.codeRepo == nil {
		return nil
	}
	var all []model.Code
	for _, g := range []string{"urgency_reason_common", "urgency_reason_rfid", "urgency_reason_klas", "urgency_reason_web"} {
		cs, _ := h.codeRepo.ActiveByGroup(g)
		all = append(all, cs...)
	}
	return all
}

func receiptCustomersJSON(list []model.Customer) template.JS {
	type row struct {
		ID          string `json:"id"`
		OrgName     string `json:"org_name"`
		ShortName   string `json:"short_name"`
		Region      string `json:"region"`
		Provisional bool   `json:"provisional"`
	}
	out := make([]row, 0, len(list))
	for _, c := range list {
		out = append(out, row{
			ID: c.CustomerID, OrgName: c.OrgName, ShortName: c.ShortName, Region: c.Region,
			Provisional: c.IsProvisional,
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return template.JS("[]")
	}
	return template.JS(b)
}

func formVals(c echo.Context, key string) []string {
	req := c.Request()
	ct := req.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		_ = req.ParseMultipartForm(32 << 20)
		if req.MultipartForm != nil {
			return req.MultipartForm.Value[key]
		}
	}
	_ = req.ParseForm()
	return req.PostForm[key]
}

func formAt(ss []string, i int) string {
	if i < 0 || i >= len(ss) {
		return ""
	}
	return strings.TrimSpace(ss[i])
}

func (h *ASHandler) resolveAssigneeCode(code, custom string) (name, userID string) {
	code = strings.TrimSpace(code)
	custom = strings.TrimSpace(custom)
	if code == "custom" {
		return custom, ""
	}
	if code == "" {
		return "", ""
	}
	if h.userRepo != nil {
		if u, _ := h.userRepo.GetByID(code); u != nil {
			return u.FullName, u.UserID
		}
	}
	return code, ""
}

// parseEquipmentRows 신규 접수 화면의 장비별 행. 필드가 없으면 nil (기존 단일 폼). §34.2.1
func (h *ASHandler) parseEquipmentRows(c echo.Context, base *model.ASReceipt) []*model.ASReceipt {
	assets := formVals(c, "eq_asset_id")
	symptoms := formVals(c, "eq_symptom")
	urgencies := formVals(c, "eq_urgency")
	reasons := formVals(c, "eq_urgency_reason")
	reasonNotes := formVals(c, "eq_urgency_note")
	visits := formVals(c, "eq_visit_date")
	codes := formVals(c, "eq_assigned_code")
	customs := formVals(c, "eq_assigned_custom")
	groups := formVals(c, "eq_work_group_id")
	n := len(assets)
	if len(symptoms) > n {
		n = len(symptoms)
	}
	if n == 0 {
		return nil
	}
	var out []*model.ASReceipt
	for i := 0; i < n; i++ {
		asset := formAt(assets, i)
		symptom := formAt(symptoms, i)
		if asset == "" && symptom == "" {
			continue
		}
		row := *base
		row.AssetID = asset
		row.Symptom = symptom
		if len(reasons) > 0 {
			reason := formAt(reasons, i)
			if reason == "" {
				reason = model.UrgencyReasonNone
			}
			row.UrgencyReason = reason
			row.UrgencyReasonNote = formAt(reasonNotes, i)
			row.Urgency = model.UrgencyFromReason(reason)
		} else if u := formAt(urgencies, i); u != "" {
			row.Urgency = u
		}
		rawVisit := formAt(visits, i)
		row.VisitScheduledDate = normalizeVisitDate(rawVisit)
		applyReceiptDerivedFields(&row)
		code := formAt(codes, i)
		custom := formAt(customs, i)
		gid := formAt(groups, i)
		if code != "" || custom != "" || gid != "" {
			row.AssignedTo, row.AssignedUserID = h.resolveAssigneeCode(code, custom)
			row.WorkGroupID = gid
			row.WorkGroupName = ""
			if gid != "" && h.groups != nil {
				if g, _ := h.groups.Get(gid); g != nil {
					row.WorkGroupName = g.Name
					if strings.TrimSpace(row.AssignedTo) == "" {
						row.AssignedTo = g.Name
					}
				}
			}
		}
		out = append(out, &row)
	}
	return out
}

func equipmentVisitDateYearErr(c echo.Context) bool {
	for _, raw := range formVals(c, "eq_visit_date") {
		raw = strings.TrimSpace(raw)
		if raw != "" && normalizeVisitDate(raw) == "" {
			return true
		}
	}
	return false
}

func (h *ASHandler) applyDirectCustomer(c echo.Context, as *model.ASReceipt) (official bool, err error) {
	if as == nil || strings.TrimSpace(c.FormValue("customer_direct")) != "1" {
		return false, nil
	}
	if h.customerRepo == nil {
		return false, fmt.Errorf("고객 저장소를 쓸 수 없습니다")
	}
	id, official, err := h.customerRepo.ResolveProvisional(
		currentOrg(c),
		c.FormValue("org_name_direct"),
		c.FormValue("contact_direct"),
		c.FormValue("phone_direct"),
		ctxString(c, "user_name"),
	)
	if err != nil {
		return false, err
	}
	as.CustomerID = id
	return official, nil
}

func (h *ASHandler) CustomerMatch(c echo.Context) error {
	if !canReceiveAS(c) && !canProcessAS(c) {
		return echo.ErrForbidden
	}
	name := strings.TrimSpace(c.QueryParam("name"))
	if name == "" {
		return c.JSON(http.StatusOK, map[string]interface{}{"found": false})
	}
	exist, err := h.customerRepo.FindByNormalizedOrgName(currentOrg(c), name)
	if err != nil {
		return err
	}
	if exist == nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"found": false})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"found": true, "official": !exist.IsProvisional,
		"customer_id": exist.CustomerID, "org_name": exist.OrgName,
	})
}

func (h *ASHandler) UpdateCustomerDirect(c echo.Context) error {
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if !canEditASReceipt(c, as) {
		return redirectASReceiptEditDenied(c, id, "action")
	}
	if !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	if _, err := h.applyDirectCustomer(c, as); err != nil {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+url.QueryEscape(err.Error())))
	}
	if err := h.repo.UpdateReceipt(as); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

func (h *ASHandler) Create(c echo.Context) error {
	if !canReceiveAS(c) {
		return echo.ErrForbidden
	}
	base := h.parseReceiptForm(c)
	rows := h.parseEquipmentRows(c, base)
	if len(rows) == 0 {
		rows = []*model.ASReceipt{base}
	}
	if _, err := h.applyDirectCustomer(c, base); err != nil {
		if len(rows) > 0 {
			rows[0].CustomerID = base.CustomerID
		}
		return h.renderNewValidation(c, base, rows, err.Error(), -1)
	}
	for _, r := range rows {
		if r != nil {
			r.CustomerID = base.CustomerID
		}
	}
	if err := h.checkReceiptProject(c, base.CustomerID, base.ProjectID); err != nil { // 95-229
		return h.renderNewValidation(c, base, rows, httpErrMessage(err), -1)
	}
	if raw := strings.TrimSpace(c.FormValue("visit_scheduled_date")); raw != "" && base.VisitScheduledDate == "" {
		return h.renderNewValidation(c, base, rows, "date_year", -1)
	}
	if equipmentVisitDateYearErr(c) {
		return h.renderNewValidation(c, base, rows, "date_year", -1)
	}
	extras, extraErr := parseExtraSiteReceipts(c, base)
	if extraErr != "" {
		return h.renderNewValidation(c, base, rows, extraErr, -1)
	}
	if 1+len(extras) > 20 {
		return h.renderNewValidation(c, base, rows, "extra_sites_max", -1)
	}
	if requiresAssigneeChoice(c) {
		for i, as := range rows {
			if as != nil && !assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
				return h.renderNewValidation(c, base, rows, errAssigneeRequired, i)
			}
		}
	} else {
		// 95-282: 기술 역할이 담당자를 비운 채 저장하면 본인을 기본 담당자로 둔다(조직관리자·지원은 위에서 선택 필수).
		for _, as := range rows {
			h.defaultAssigneeToSelf(c, as, currentOrg(c))
		}
	}
	submitTok := strings.TrimSpace(c.FormValue("submit_token"))
	if ids, ok := lookupASSubmitToken(submitTok); ok {
		setFlashOKCookie(c, flashOKSaved, ids)
		if len(ids) >= 2 {
			return c.Redirect(http.StatusSeeOther, "/as")
		}
		return c.Redirect(http.StatusSeeOther, asOpenHref(ids[0]))
	}
	if submitTok != "" && strings.TrimSpace(c.FormValue("confirm_dup")) != "1" && base != nil && h.repo != nil {
		dup, _ := h.repo.FindRecentDuplicate(currentOrg(c), base.CustomerID, firstCreateSymptom(base, rows), time.Minute)
		if dup != nil {
			return h.renderASNewDup(c, base, rows, dup)
		}
	}
	if len(extras) > 0 {
		rows = append(rows, extras...)
	}
	if len(rows) >= 2 {
		gid := repository.NewReceiptGroupID()
		for _, r := range rows {
			r.ReceiptGroupID = gid
		}
	}
	var first *model.ASReceipt
	var createdIDs []string
	for i, as := range rows {
		applyReceiptDerivedFields(as)
		if err := h.repo.Create(as); err != nil {
			log.Printf("AS 접수 등록 실패: %v", err)
			return c.Redirect(http.StatusSeeOther, "/as/new?err="+receiptCreateErrQuery(err))
		}
		logUnassignedCreated(c, unassignedPathReceipt, as) // 95-282
		if strings.TrimSpace(c.FormValue("assignee_multi")) == "1" {
			if sel, err := ParseSelection(c, h.pickerDeps(), PickerSpec{AllowGroups: true, AllowExternal: true}); err == nil && !sel.Empty() {
				_ = repository.SaveAssignees(h.db, repository.AssigneeTargetASReceipt, as.ASID, sel.People, sel.GroupID())
			}
		}
		h.syncASPlannedDailyTask(as.ASID)
		if h.notices != nil {
			if strings.TrimSpace(as.WorkGroupID) != "" {
				h.notices.RecordGroup(c, model.AssignNoticeSourceAS, as.ASID, as.WorkGroupID)
			} else {
				h.notices.Record(c, model.AssignNoticeSourceAS, as.ASID, as.AssignedTo, as.AssignedUserID, "", "")
			}
		}
		createdIDs = append(createdIDs, as.ASID)
		if i == 0 {
			h.saveKeywordChecks(c, as.ASID, model.KWFieldSymptom)
			first = as
			if h.attach != nil {
				if files, err := uploadFileHeaders(c); err == nil && len(files) > 0 {
					if err := h.attach.saveReceiptPhotos(as.ASID, strings.TrimSpace(c.FormValue("photo_memo")), files); err != nil {
						msg := err.Error()
						if httpErr, ok := err.(*echo.HTTPError); ok {
							if s, ok := httpErr.Message.(string); ok {
								msg = s
							}
						}
						return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(as.ASID, "err="+url.QueryEscape(msg)))
					}
				}
			}
		}
		h.rebuildDictKeywordLinks(as.ASID)
	}
	if first == nil {
		return c.Redirect(http.StatusSeeOther, "/as/new?err="+url.QueryEscape("증상을 입력하세요"))
	}
	rememberASSubmitToken(submitTok, createdIDs)
	setFlashOKCookie(c, flashOKSaved, createdIDs)
	if len(createdIDs) >= 2 {
		return c.Redirect(http.StatusSeeOther, "/as")
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(first.ASID))
}

func firstCreateSymptom(base *model.ASReceipt, rows []*model.ASReceipt) string {
	if len(rows) > 0 && rows[0] != nil && strings.TrimSpace(rows[0].Symptom) != "" {
		return rows[0].Symptom
	}
	if base != nil {
		return base.Symptom
	}
	return ""
}

func (h *ASHandler) renderASNewDup(c echo.Context, base *model.ASReceipt, rows []*model.ASReceipt, dup *model.ASReceipt) error {
	c.Set("as_dup", dup)
	return h.renderASNew(c, base, eqRowsFromReceipts(rows, -1), "", http.StatusUnprocessableEntity, postedReceiptPhotos(c))
}

func (h *ASHandler) Edit(c echo.Context) error {
	id := c.Param("id")
	as, err := h.asInScope(c, id)
	if err != nil {
		return err
	}
	if !canEditASReceipt(c, as) {
		return redirectASReceiptEditDenied(c, id, "show")
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "show")
	}

	customers, _ := h.customerRepo.ListForReceiptIncluding(as.CustomerID)
	channels, _ := h.codeRepo.ActiveByGroup("receipt_channel")
	urgReasons := h.urgencyReasonCodes()
	assignees := listAssignableForPicker(h.userRepo, c)

	var assets []model.Asset
	var contacts []model.Contact
	var history []model.ASHistoryItem
	if as.CustomerID != "" {
		assets, _ = h.assetRepo.ListByCustomer(as.CustomerID)
		contacts, _ = h.contactRepo.ListByCustomer(as.CustomerID)
		history, _ = h.repo.ListPastHistory(as.CustomerID, as.ASID, 50)
	}

	data := map[string]interface{}{
		"Title": "AS 접수 수정", "Active": NavAS, "IsNew": false,
		"AS": as, "Customers": customers, "Assets": assets, "Contacts": contacts,
		"Channels": channels, "UrgencyReasons": urgReasons,
		"Assignees":        assignees,
		"WorkGroups":       h.visibleWorkGroups(c),
		"CustomersJSON":    receiptCustomersJSON(customers),
		"ReceiptLocal":     as.ReceiptDatetime.Format("2006-01-02T15:04"),
		"CanEditVisitDate": canEditVisitDate(c, as),
		"History":          history,
		"Err":              c.QueryParam("err"),
		"KeywordChecks":    h.keywordChecks(as.ASID, model.KWFieldSymptom, as.Symptom),
		"KeywordField":     model.KWFieldSymptom,
		"CanReceive":       canReceiveAS(c),
		"CanSave":          canSaveASReceipt(c, as, h.canModifyAS(c, as)),
		"AssigneeRequired": requiresAssigneeChoice(c),
		"FocusAssignee":    c.QueryParam("focus") == "assignee",
	}
	h.mergeReceiptPhotoData(c, as, data)
	h.attachASSplitView(as, data)
	data["PhotoRedirect"] = "/as/" + as.ASID + "/edit"
	data["ReceiptGallery"] = receiptGalleryFromPage(as, data)
	return c.Render(http.StatusOK, "as/form.html", data)
}

func (h *ASHandler) UpdateReceipt(c echo.Context) error {
	id := c.Param("id")
	existing, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if !canEditASReceipt(c, existing) {
		return redirectASReceiptEditDenied(c, id, "show")
	}
	prevTo, prevUID := existing.AssignedTo, existing.AssignedUserID
	if isASClosedStatus(existing.Status) && !h.canModifyAS(c, existing) {
		return h.redirectLocked(c, id, "show")
	}
	as := h.parseReceiptForm(c)
	if _, err := h.applyDirectCustomer(c, as); err != nil {
		return c.Redirect(http.StatusSeeOther, "/as/"+id+"/edit?err="+url.QueryEscape(err.Error()))
	}
	as.ASID = existing.ASID
	as.ASNumber = existing.ASNumber
	if as.ProjectID != "" && as.ProjectID != strings.TrimSpace(existing.ProjectID) { // 95-229: 바꾼 사업만 검증한다
		if err := h.checkReceiptProject(c, as.CustomerID, as.ProjectID); err != nil {
			return c.Redirect(http.StatusSeeOther, "/as/"+id+"/edit?err="+url.QueryEscape(httpErrMessage(err)))
		}
	}
	if as.ReceiptDatetime.IsZero() {
		as.ReceiptDatetime = existing.ReceiptDatetime
	}
	if raw := strings.TrimSpace(c.FormValue("visit_scheduled_date")); raw != "" && as.VisitScheduledDate == "" {
		return c.Redirect(http.StatusSeeOther, "/as/"+id+"/edit?err=date_year")
	}
	as.WorkGroupID = strings.TrimSpace(c.FormValue("work_group_id"))
	if requiresAssigneeChoice(c) && !assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
		return rejectAssigneeRequired(c, "/as/"+id+"/edit")
	}
	// 방문 예정일: 관리자·배정담당자만 변경. 그 외는 기존 값 유지. 확정은 서버가 날짜로 채운다. §34.2.3
	if !canEditVisitDate(c, existing) {
		as.VisitScheduledDate = existing.VisitScheduledDate
	}
	applyReceiptDerivedFields(as)
	as.PreserveTransferFollowupClone(existing)
	if err := h.repo.UpdateReceipt(as); err != nil {
		return err
	}
	h.syncASPlannedDailyTask(id)
	if err := h.applyPostedASAssets(c, as); err != nil {
		return redirectASSplitErr(c, "/as/"+id+"/edit", err)
	}
	if h.notices != nil {
		h.notices.Record(c, model.AssignNoticeSourceAS, id, as.AssignedTo, as.AssignedUserID, prevTo, prevUID)
	}
	h.saveKeywordChecks(c, id, model.KWFieldSymptom)
	h.rebuildDictKeywordLinks(id)
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// UpdateVisitDate 상세에서 방문 예정일만 수정 (관리자·배정담당자)
func (h *ASHandler) UpdateVisitDate(c echo.Context) error {
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if !canEditVisitDate(c, as) {
		return echo.ErrForbidden
	}
	date, err := model.ParseAppDate(c.FormValue("visit_scheduled_date"))
	if err != nil {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=date_year"))
	}
	confirmed := model.SyncScheduleConfirmed(date)
	if err := h.repo.UpdateVisitScheduledDate(id, date, confirmed); err != nil {
		return err
	}
	h.syncASPlannedDailyTask(id)
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// syncASPlannedDailyTask 담당자가 있으면 일일업무(work_tasks)를 만들고/맞춘다. §42.2
// 예정일이 없어도 올린다(날짜는 비움). 담당자 없으면 일일업무에서 내린다.
func (h *ASHandler) syncASPlannedDailyTask(asID string) {
	if h.wbRepo == nil || strings.TrimSpace(asID) == "" {
		return
	}
	as, err := h.repo.GetByID(repository.OrgAll, asID)
	if err != nil || as == nil {
		return
	}
	if err := h.wbRepo.SyncASDailyTaskFromReceipt(as); err != nil {
		log.Printf("AS 일일업무 동기화 실패 %s: %v", asID, err)
	}
}

func (h *ASHandler) Show(c echo.Context) error {
	id := c.Param("id")
	as, err := h.asInScope(c, id)
	if err != nil {
		return err
	}

	embed := c.QueryParam("embed") == "1"
	legacy := c.QueryParam("legacy") == "1"
	if !embed && !legacy {
		loc := asOpenHref(id)
		if qs := strings.TrimSpace(c.QueryString()); qs != "" {
			loc += "?" + qs
		}
		return c.Redirect(http.StatusFound, loc)
	}

	var customer *model.Customer
	if as.CustomerID != "" {
		customer, _ = h.customerRepo.GetByID(as.CustomerID)
	}
	var asset *model.Asset
	if as.AssetID != "" {
		asset, _ = h.assetRepo.GetByID(as.AssetID)
	}
	reopens, _ := h.repo.ListReopens(as.ASID)
	followups, _ := h.repo.ListTransferFollowups(as.ASID)
	var parent *model.ASReceipt
	if as.ParentASID != "" {
		parent, _ = h.asInScope(c, as.ParentASID)
	}
	assignees := listAssignableForPicker(h.userRepo, c)

	var dailyTask *model.WorkTask
	if h.wbRepo != nil {
		dailyTask, _ = h.wbRepo.GetTaskBySource(model.WBSourceAS, as.ASID)
	}

	if cats, err := h.repo.ListCauseCategoriesForOrgAll(as.OrgID); err == nil {
		as.CauseCatLabel = model.CauseCat1Label(as.CauseCat1, as.CauseCat1Custom, model.CauseCategoryLabels(cats))
	}
	closed := isASClosedStatus(as.Status)
	unlocked, unlockExp, _ := h.unlockActive(c, as.ASID)
	canMod := h.canModifyAS(c, as)
	now := time.Now()
	unlockExpLocal := ""
	if unlocked && !unlockExp.IsZero() {
		unlockExpLocal = unlockExp.Format("15:04")
	}
	active := NavAS
	if legacy {
		active = NavASShowLegacy
	}
	data := map[string]interface{}{
		"Title": as.ASNumber, "Active": active, "AS": as,
		"Customer": customer, "Asset": asset,
		"ParentAS":          parent,
		"Reopens":           reopens,
		"TransferFollowups": followups,
		"Assignees":         assignees,
		"DailyTask":         dailyTask,
		"CanPlanEdit":       dailyTask != nil && canPlanEditTask(c, dailyTask),
		"PlanEditHref":      planEditHrefFromTask(dailyTask),
		"CanMoveAdminWork":  !embed && canMoveASToAdminWork(c, as),
		"CanReopen":         closed && canReceiveAS(c) && !embed,
		"CanReceive":        canReceiveAS(c),
		"CanProcess":        canProcessAS(c) && (!closed || canMod),
		"IsClosed":          closed,
		"EditUnlocked":      unlocked,
		"UnlockExpires":     unlockExpLocal,
		"CanUnlockEdit":     closed && isAdminRole(c) && !unlocked && !embed && !isASOwner(c, as),
		"CanEditReceipt":    !embed && canSaveASReceipt(c, as, canMod),
		"CanOwnerEdit":      closed && canMod,
		"CanDelete":         !embed && h.canDeleteThis(c, as),
		"ActionSets":        h.actionSetsOrVirtual(as),
		"CanWriteDaily":     !embed && canWriteWorkboard(c) && !closed,
		"TodayLocal":        now.Format("2006-01-02"),
		"ActionErr":         actionErrMessage(c.QueryParam("err")),
		"ActionOK":          asShowOK(c.QueryParam("ok")),
		"OpenDaily":         !embed && c.QueryParam("daily") == "1",
		"Embed":             embed,
		"LegacyBanner":      legacy && !embed,
	}
	if as.ReceiptGroupID != "" {
		mates, _ := h.repo.ListByReceiptGroup(as.ReceiptGroupID)
		data["GroupMates"] = mates
	}
	if h.kwRepo != nil {
		if links, err := h.kwRepo.LinksByAS(as.ASID); err == nil && len(links) > 0 {
			data["KeywordLinks"] = links
		}
	}
	if embed {
		data["HideNav"] = true
		data["UserName"] = ctxString(c, "user_name")
		data["UserRole"] = ctxString(c, "role")
		data["Username"] = ctxString(c, "username")
		data["UserID"] = ctxString(c, "user_id")
		data["PhotoRedirect"] = "/as/" + as.ASID + "?embed=1"
	} else {
		data["PhotoRedirect"] = asLegacyHref(as.ASID)
	}
	h.mergeReceiptPhotoData(c, as, data)
	h.mergeASReportData(c, as, data)
	h.mergeSupportPageData(c, as, data)
	h.attachASSplitView(as, data)
	if items, _ := h.repo.ListAffectedAssets(as.ASID); len(items) > 0 {
		data["AffectedLine"] = repository.AffectedLine(items)
	}
	return c.Render(http.StatusOK, "as/show.html", data)
}

func (h *ASHandler) mergeReceiptPhotoData(c echo.Context, as *model.ASReceipt, data map[string]interface{}) {
	if as == nil {
		return
	}
	var photos []model.Attachment
	if h.attachRepo != nil {
		photos, _ = h.attachRepo.ListReceiptPhotos(as.ASID)
	}
	assetCount := 0
	if as.AssetID != "" && h.attachRepo != nil {
		assetCount, _ = h.attachRepo.CountByRef(model.RefTypeAsset, as.AssetID)
	}
	closed := isASClosedStatus(as.Status)
	canMod := h.canModifyAS(c, as)
	canEdit := canManageReceiptPhoto(c, as) && (!closed || canMod)
	if embed, _ := data["Embed"].(bool); embed {
		canEdit = false
	}
	data["ReceiptPhotos"] = photos
	data["ReceiptPhotoCount"] = len(photos)
	data["CanEditPhotos"] = canEdit
	data["CanPromote"] = (canWriteMaster(c) || canReceiveAS(c)) && as.AssetID != ""
	data["AssetImageCount"] = assetCount
	if _, ok := data["PhotoRedirect"].(string); !ok {
		data["PhotoRedirect"] = asOpenHref(as.ASID)
	}
	data["PhotoSectionTitle"] = "증상 사진"
	data["HideIfEmpty"] = false
	data["ReceiptGallery"] = receiptGalleryFromPage(as, data)
}

// Action 조치 전용 화면 — 쓰기 권한 없으면 조회 전용(버튼·저장 숨김)
func (h *ASHandler) Action(c echo.Context) error {
	id := c.Param("id")
	var as *model.ASReceipt
	var err error
	if draft, ok := c.Get("as_receipt_draft").(*model.ASReceipt); ok && draft != nil {
		as = draft
	} else {
		as, err = h.asInScope(c, id)
		if err != nil {
			return err
		}
	}

	processes, _ := h.processRepo.ListByAS(id)
	workItems, _ := h.workRepo.ListByAS(id)
	var attachments []model.Attachment
	if h.attachRepo != nil {
		attachments, _ = h.attachRepo.ListByRef("as", id)
	}
	procTypes, _ := h.codeRepo.ActiveByGroup("process_type")
	procTypes = filterSelectableProcessTypes(procTypes)
	causeTypes, _ := h.codeRepo.ActiveByGroup("cause_type")
	resultCodes, _ := h.codeRepo.ActiveByGroup("result_code")
	causeCats, _ := h.listCauseCategoriesForAS(as)
	labelCats, _ := h.repo.ListCauseCategoriesForOrgAll(as.OrgID)
	var causeCatL1 []model.CauseCategory
	for _, cat := range causeCats {
		if cat.Level == 1 && cat.Code != model.CauseCatCustom {
			causeCatL1 = append(causeCatL1, cat)
		}
	}
	as.CauseCatLabel = model.CauseCat1Label(as.CauseCat1, as.CauseCat1Custom, model.CauseCategoryLabels(labelCats))
	customRecent, _ := h.repo.ListCauseCat1CustomRecent(currentOrg(c), 20)
	assignees := ensurePickerUsers(h.userRepo, listAssignableForPicker(h.userRepo, c), as.AssignedUserID, currentUserID(c))
	applySupportAssigneeDefault(c, as)
	contacts, _ := h.contactRepo.ListByCustomer(as.CustomerID)

	var dailyTask *model.WorkTask
	if h.wbRepo != nil {
		dailyTask, _ = h.wbRepo.GetTaskBySource(model.WBSourceAS, as.ASID)
	}

	var parent *model.ASReceipt
	if as.ParentASID != "" {
		parent, _ = h.asInScope(c, as.ParentASID)
	}
	followups, _ := h.repo.ListTransferFollowups(as.ASID)

	closed := isASClosedStatus(as.Status)
	unlocked, unlockExp, _ := h.unlockActive(c, as.ASID)
	canMod := h.canModifyAS(c, as)
	now := time.Now()
	startLocal := ""
	if as.StartDatetime != nil && !as.StartDatetime.IsZero() {
		startLocal = as.StartDatetime.Format("2006-01-02 15:04")
	}
	completeLocal := ""
	if as.CompleteDatetime != nil && !as.CompleteDatetime.IsZero() {
		completeLocal = as.CompleteDatetime.Format("2006-01-02T15:04")
	}
	cancelLocal := now.Format("2006-01-02")
	if as.CancelDatetime != nil && !as.CancelDatetime.IsZero() {
		cancelLocal = as.CancelDatetime.Format("2006-01-02")
	}

	canProcess := canProcessAS(c) && (canMod || !closed)
	// 쓰기 불가(옵저버 등)면 항상 조회 전용 — 저장·완료 버튼 비표시
	readOnly := !canProcess
	showWorkflow := canProcess && !closed && (as.Status == "received" || as.Status == "assigned" || as.Status == "in_progress" || as.Status == "hold" || as.Status == model.StatusPartialComplete)
	workflowHoldMode := as.Status == "hold"
	showTransferComplete := as.Status == "transfer" && canProcess
	confirmerIsCustom := as.CustomerConfirmer != ""
	if confirmerIsCustom {
		for _, ct := range contacts {
			if ct.FullName == as.CustomerConfirmer {
				confirmerIsCustom = false
				break
			}
		}
	}
	unlockExpLocal := ""
	if unlocked && !unlockExp.IsZero() {
		unlockExpLocal = unlockExp.Format("15:04")
	}
	titleSuffix := " · 조치"
	if closed {
		titleSuffix = " · 조치 완료"
	}
	if readOnly && !closed {
		titleSuffix = " · 조치 (조회)"
	}
	asPickerStored := map[string]string{}
	if id := strings.TrimSpace(as.AssignedUserID); id != "" {
		asPickerStored[id] = as.AssignedTo
	}
	assignees = ensurePickerUsersNamed(h.userRepo, assignees, asPickerStored, as.AssignedUserID)
	as.AssignedTo = userDisplayName(h.userRepo, as.AssignedUserID, as.AssignedTo)

	data := map[string]interface{}{
		"Title": as.ASNumber + titleSuffix, "Active": NavAS, "AS": as,
		"ParentAS":          parent,
		"TransferFollowups": followups,
		"Processes":         processes, "WorkItems": workItems, "Attachments": attachments,
		"ProcTypes": procTypes, "CauseTypes": causeTypes, "ResultCodes": resultCodes,
		"CauseCatL1":           causeCatL1,
		"CauseCatCustomRecent": customRecent,
		"CauseCategoriesJSON":  causeCategoriesJSON(causeCats),
		"CauseFreeInput":       model.CauseCatalogEmpty(causeCats),
		"ActionResults":        model.ActionResultOptions(),
		"Assignees":            assignees,
		"PickerNames":          overlayPickerStoredNames(h.userRepo, pickerNamesFor(h.userRepo, assignees, as.AssignedUserID), asPickerStored),
		"PickerOwnerID":        pickerOwnerID(assignees, as),
		"PickerUserIDs":        pickerSelectedIDs(assignees, as),
		"PickerOwnerName":      userDisplayName(h.userRepo, as.AssignedUserID, as.AssignedTo),
		"WorkGroups":           h.visibleWorkGroups(c),
		"GroupMembers":         h.groupMembersForAS(c, as),
		"Contacts":             contacts,
		"DailyTask":            dailyTask,
		"PlanPeriod":           asPlanPeriodView(as, dailyTask, now.Format("2006-01-02")),
		"CanPlanEdit":          dailyTask != nil && canPlanEditTask(c, dailyTask),
		"PlanEditHref":         planEditHrefFromTask(dailyTask),
		"IsClosed":             closed,
		"EditUnlocked":         unlocked,
		"UnlockExpires":        unlockExpLocal,
		"CanUnlockEdit":        closed && isAdminRole(c) && !unlocked && !isASOwner(c, as),
		"CanOwnerEdit":         closed && canMod,
		"CanProcess":           canProcess,
		"ReadOnly":             readOnly,
		"ShowWorkflow":         showWorkflow,
		"WorkflowHoldMode":     workflowHoldMode,
		"ShowTransferComplete": showTransferComplete,
		"ConfirmerIsCustom":    confirmerIsCustom,
		"ProcessNowLocal":      now.Format("2006-01-02T15:04"),
		"StartLocal":           startLocal,
		"CompleteLocal":        completeLocal,
		"CancelLocal":          cancelLocal,
		"TodayLocal":           now.Format("2006-01-02"),
		"WorkerDefault":        asWorkerDefault(c, as),
		"AssigneeRequired":     requiresAssigneeChoice(c),
		"FocusAssignee":        c.QueryParam("focus") == "assignee",
		"OnBehalf":             !sessionOwnsAS(c, as),
		"ActionErr":            c.QueryParam("err"),
		"ActionErrMsg":         actionErrMessagePrefixed(c),
		"AttachErrMsg":         attachErrMessage(c.QueryParam("err")),
		"ActionWarn":           c.QueryParam("warn"),
		"ActionWarnMsg":        actionWarnMessage(c.QueryParam("warn")),
		"ActionOK":             asShowOK(c.QueryParam("ok")),
		"ApplyN":               c.QueryParam("apply_n"),
		"ApplySkip":            c.QueryParam("apply_skip"),
		"ConclusionDraft":      asConclusionDraft(as, processes),
		"CanReceive":           canReceiveAS(c),
		"KeywordChecks":        h.keywordChecks(as.ASID, model.KWFieldAction, as.ActionTaken+" "+as.Symptom),
		"KeywordField":         model.KWFieldAction,
		"ActionSets":           h.actionSetsOrVirtual(as),
		"TimeSlots":            model.TimeSlotOptions(),
		"DurationOpts":         model.DurationMinOptions(),
		"TodayDate":            now.Format("2006-01-02"),
		"BackURL":              requestBackOrHome(c),
		"CanMoveAdminWork":     canMoveASToAdminWork(c, as),
		"CanReopen":            closed && canReceiveAS(c),
		"CanEditReceipt":       canSaveASReceipt(c, as, canMod),
		"CanDelete":            h.canDeleteThis(c, as),
	}
	h.attachAffectedView(c, as, data)
	if n := resolvePersonLabel(h.userRepo, as.AssignedUserID, as.AssignedTo); n != "" {
		as.AssignedTo = n
	}
	if sets, ok := data["ActionSets"].([]model.ASActionSet); ok && len(sets) > 0 {
		extraIDs := []string{as.AssignedUserID, currentUserID(c)}
		for i := range sets {
			if n := resolvePersonLabel(h.userRepo, sets[i].AssignedUserID, sets[i].AssignedTo); n != "" {
				sets[i].AssignedTo = n
			}
			extraIDs = append(extraIDs, sets[i].AssignedUserID)
		}
		assignees = ensurePickerUsers(h.userRepo, assignees, extraIDs...)
		data["Assignees"] = assignees
		data["PickerNames"] = pickerNamesFor(h.userRepo, assignees, extraIDs...)
		if oid := pickerOwnerID(assignees, as); oid != "" {
			data["PickerOwnerID"] = oid
			data["PickerUserIDs"] = []string{oid}
		}
		data["DraftSetN"] = countSavedActionSets(sets)
		data["LastActionSet"] = sets[len(sets)-1]
		stored := 0
		for _, s := range sets {
			if !s.Virtual {
				stored++
			}
		}
		data["HasStoredSets"] = stored > 1
	}
	if as.ReceiptGroupID != "" {
		mates, _ := h.repo.ListByReceiptGroup(as.ReceiptGroupID)
		data["GroupMates"] = mates
	}
	if as.CustomerID != "" && h.customerRepo != nil {
		if customer, _ := h.customerRepo.GetByID(as.CustomerID); customer != nil {
			data["Customer"] = customer
		}
	}
	if as.AssetID != "" && h.assetRepo != nil {
		if asset, _ := h.assetRepo.GetByID(as.AssetID); asset != nil {
			data["Asset"] = asset
		}
	}
	h.mergeActionPartsData(c, as, data)
	h.mergeReceiptPhotoData(c, as, data)
	data["CanEditPhotos"] = false
	data["CanPromote"] = false
	data["PhotoRedirect"] = asOpenHref(as.ASID)
	data["PhotoSectionTitle"] = "접수 시 증상 사진"
	data["PhotoPanelClass"] = "bg-sky-50 border-2 border-sky-200"
	data["HideIfEmpty"] = true
	data["ReceiptGallery"] = receiptGalleryFromPage(as, data)
	h.mergeActionPhotoData(as, data, canProcess && !readOnly)
	h.mergeASReportData(c, as, data)
	h.mergeSupportPageData(c, as, data)
	h.attachASProjectPicker(c, as, data)
	h.attachASSplitView(as, data)
	data["OfferReport"] = c.QueryParam("report") == "1" && canIssueASReportStatus(as.Status)
	status := http.StatusOK
	if n, ok := c.Get("as_parts_http").(int); ok && n > 0 {
		status = n
	}
	return c.Render(status, "as/action.html", data)
}

func (h *ASHandler) mergeActionPhotoData(as *model.ASReceipt, data map[string]interface{}, canEdit bool) {
	if as == nil {
		return
	}
	var photos []model.Attachment
	if h.attachRepo != nil {
		photos, _ = h.attachRepo.ListByRef(model.RefTypeASActionPhoto, as.ASID)
	}
	data["ActionPhotos"] = photos
	data["ActionGallery"] = PhotoGalleryVM{
		AS:                as,
		Photos:            photos,
		CanEditPhotos:     canEdit,
		CanPromote:        false,
		PhotoRedirect:     asOpenHref(as.ASID),
		PhotoSectionTitle: "조치 사진",
		PhotoPanelClass:   "bg-white border border-slate-200",
		HideIfEmpty:       false,
		PhotoMax:          model.MaxActionPhotos,
		PhotoRefType:      model.RefTypeASActionPhoto,
		PhotoAccept:       "image/*",
		PhotoHint:         "조치 과정·결과 사진 (jpg · png · webp · heic). 최대 3장.",
		PhotoEmpty:        "등록된 조치 사진이 없습니다.",
		PhotoAddLabel:     "올리기",
		PhotoGalleryID:    "action-photo",
	}
}

func (h *ASHandler) Update(c echo.Context) error {
	if !canProcessAS(c) && !canReceiveAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	prevTo, prevUID := as.AssignedTo, as.AssignedUserID
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	// 95-201 영향 장비: 첫 쓰기 전에 검증한다(오류면 입력값을 유지한 채 돌려보낸다).
	affIn, affCode := h.parseAffectedForm(c, as)
	if affCode != "" {
		setAffectedDraft(c, affIn)
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+affCode))
	}

	// 접수담당은 배정만, 기술/관리자는 처리 필드 포함
	if strings.TrimSpace(c.FormValue("assignee_multi")) == "1" {
		if formPostedAssigneeUserID(c) || strings.TrimSpace(c.FormValue("assignee_external")) != "" {
			sel, err := ParseSelection(c, h.pickerDeps(), PickerSpec{
				AllowGroups: true, AllowExternal: true, Required: requiresAssigneeChoice(c),
			})
			if err != nil {
				h.keepPostedAsDraft(c, as, h.collectPostedActionSets(c, as))
				return rejectPickerErr(c, err, asOpenHrefQuery(id, ""))
			}
			if !sel.Empty() {
				as.AssignedUserID = sel.PrimaryUserID
				if n := resolvePersonLabel(h.userRepo, sel.PrimaryUserID, sel.PrimaryName); n != "" {
					as.AssignedTo = n
				} else {
					as.AssignedTo = sel.PrimaryName
				}
				if gid := sel.GroupID(); gid != "" || c.FormValue("work_group_present") == "1" {
					as.WorkGroupID = gid
				}
				_ = repository.SaveAssignees(h.db, repository.AssigneeTargetASReceipt, as.ASID, sel.People, sel.GroupID())
			} else if requiresAssigneeChoice(c) {
				h.keepPostedAsDraft(c, as, h.collectPostedActionSets(c, as))
				return rejectAssigneeRequired(c, asOpenHrefQuery(id, ""))
			}
		}
		// assignee_user_id 키가 없으면 접수에 저장된 담당자를 유지한다. 로그인 사용자로 채우지 않는다.
	}
	if strings.TrimSpace(c.FormValue("assignee_multi")) != "1" {
		assignedCode := c.FormValue("assigned_to_code")
		if assignedCode == "custom" {
			as.AssignedTo = strings.TrimSpace(c.FormValue("assigned_to_custom"))
			as.AssignedUserID = ""
		} else if assignedCode != "" {
			if u, _ := h.userRepo.GetByID(assignedCode); u != nil {
				as.AssignedUserID = u.UserID
				as.AssignedTo = pickerDisplayName(*u)
			} else if n := resolvePersonLabel(h.userRepo, assignedCode, ""); n != "" {
				as.AssignedUserID = assignedCode
				as.AssignedTo = n
			} else {
				as.AssignedTo = pickerPersonLabel(assignedCode)
			}
		} else if v := c.FormValue("assigned_to"); v != "" {
			as.AssignedTo = v
			if as.AssignedUserID == "" {
				if users := listAssignableForPicker(h.userRepo, c); users != nil {
					for _, u := range users {
						if strings.TrimSpace(u.FullName) == strings.TrimSpace(v) || u.Username == v {
							as.AssignedUserID = u.UserID
							as.AssignedTo = pickerDisplayName(u)
							break
						}
					}
				}
			}
			if n := resolvePersonLabel(h.userRepo, as.AssignedUserID, as.AssignedTo); n != "" {
				as.AssignedTo = n
			} else {
				as.AssignedTo = pickerPersonLabel(as.AssignedTo)
			}
		}
		if gid := strings.TrimSpace(c.FormValue("work_group_id")); gid != "" || c.FormValue("work_group_present") == "1" {
			as.WorkGroupID = gid
		}
	}
	if requiresAssigneeChoice(c) && !assigneeFilled(as.AssignedTo, as.AssignedUserID, as.WorkGroupID) {
		h.keepPostedAsDraft(c, as, h.collectPostedActionSets(c, as))
		return rejectAssigneeRequired(c, asOpenHrefQuery(id, ""))
	}
	if strings.TrimSpace(as.WorkGroupID) != "" && strings.TrimSpace(c.FormValue("assignee_multi")) != "1" {
		worker := strings.TrimSpace(c.FormValue("worker"))
		if worker == "" {
			return rejectAssigneeRequired(c, asOpenHrefQuery(id, "err=assignee_required"))
		}
	}
	if err := checkAssigneeOrDecide(h.userRepo, repository.OrgDecisionAS, id, as.OrgID, as.AssignedTo, as.AssignedUserID, prevTo); err != nil {
		return err
	}
	var applyOut *model.ActionApplyResult
	var applyIn *model.ActionApplyInput
	formResult := ""
	prepNotes := ""
	var followupChild *model.ASReceipt
	if canProcessAS(c) {
		as.ProcessType = strings.TrimSpace(c.FormValue("process_type"))
		as.WorkPlace = model.NormalizeWorkPlace(c.FormValue("work_place"))
		as.ActionTaken = strings.TrimSpace(c.FormValue("action_taken"))
		formResult = strings.TrimSpace(c.FormValue("result_code"))
		as.ResultCode = formResult
		posted := fillEmptySetResultsFromForm(c, h.collectPostedActionSets(c, as))
		fv := newActionFormView(c, posted)
		as.ProcessTypeReason = strings.TrimSpace(fv.Get("process_type_reason"))
		na := fv.Get("action_na") == "1"
		naReason := strings.TrimSpace(fv.Get("action_na_reason"))
		if len(posted) > 0 {
			c.Set("as_posted_sets", posted)
			if last := model.LastCommittedActionSet(posted); last != nil {
				model.CopyActionSetOntoReceipt(as, *last)
				formResult = strings.TrimSpace(last.ResultCode)
				as.ResultCode = formResult
			} else {
				formResult = ""
				as.ResultCode = ""
			}
		}
		savingAction := na || as.ActionTaken != "" || formResult != ""
		if savingAction {
			resolved, code := model.ResolveActionContent(as.ActionTaken, na, naReason)
			if code != "" {
				return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+code))
			}
			as.ActionTaken = resolved
			if model.ActionContentTooShort(as.ActionTaken) && c.FormValue("action_short_ok") != "1" {
				return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+model.ActionErrShort))
			}
		}
		as.CauseDetail = strings.TrimSpace(fv.Get("cause_detail"))
		causeCats, _ := h.listCauseCategoriesForAS(as)
		cat1In, customIn := fv.Get("cause_cat1"), fv.Get("cause_cat1_custom")
		if model.CauseCatalogEmpty(causeCats) {
			if strings.TrimSpace(cat1In) == "" && strings.TrimSpace(customIn) != "" {
				cat1In = model.CauseCatCustom
			}
			as.CauseCat1 = model.CauseCatCustom
			as.CauseCat1Custom = model.NormalizeCauseCatCustom(customIn)
			as.CauseCat2 = strings.TrimSpace(fv.Get("cause_cat2"))
			as.CauseCat3 = strings.TrimSpace(fv.Get("cause_cat3"))
			as.CauseType = ""
		} else if code := model.ApplyCauseCat1(as, cat1In, customIn); code != "" && (na || as.ActionTaken != "" || formResult != "") {
			h.keepPostedAsDraft(c, as, posted)
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+code+focusSetQuery(fv)))
		} else if as.CauseCat1 != model.CauseCatCustom {
			as.CauseCat2 = strings.TrimSpace(fv.Get("cause_cat2"))
			as.CauseCat3 = strings.TrimSpace(fv.Get("cause_cat3"))
			as.CauseType = model.CauseTypeFromCat2(causeCats, as.CauseCat2)
		} else {
			as.CauseType = ""
		}
		as.RevisitReason = strings.TrimSpace(c.FormValue("revisit_reason"))
		prepNotes = strings.TrimSpace(c.FormValue("revisit_prep"))
		confCode := c.FormValue("customer_confirmer_code")
		if confCode == "custom" {
			as.CustomerConfirmer = strings.TrimSpace(c.FormValue("customer_confirmer_custom"))
		} else if confCode != "" {
			as.CustomerConfirmer = confCode
		} else {
			as.CustomerConfirmer = strings.TrimSpace(c.FormValue("customer_confirmer"))
		}
		// 착수시각은 폼에서 받지 않는다. 첫 조치의 process_datetime으로 서버가 채운다(§4.2 · §12.5-4).
		if t, ok := parseFormDatetime(c.FormValue("complete_datetime")); ok {
			as.CompleteDatetime = &t
		}
		if as.ProcessType != model.ProcessTypeUndetermined {
			as.ProcessTypeReason = ""
		}
		if as.ProcessType == model.ProcessTypeVisit {
			if w := normalizeVisitDate(c.FormValue("work_date")); w != "" {
				as.VisitDate = w
			} else if v := normalizeVisitDate(c.FormValue("visit_date")); v != "" {
				as.VisitDate = v
			}
		} else {
			as.VisitDate = ""
		}

		nextVisit := normalizeVisitDate(c.FormValue("visit_scheduled_date"))
		confirmDate := normalizeVisitDate(c.FormValue("confirm_scheduled_date"))
		revisitDate := normalizeVisitDate(c.FormValue("revisit_scheduled_date"))
		scheduleConfirmed := c.FormValue("schedule_confirmed") == "1"
		transferDetail := strings.TrimSpace(c.FormValue("transfer_detail"))
		confirmTarget := strings.TrimSpace(c.FormValue("confirm_target"))
		confirmContact := strings.TrimSpace(c.FormValue("confirm_contact"))
		createRevisit := c.FormValue("create_revisit_after") == "1"
		revisitConfirmed := c.FormValue("revisit_schedule_confirmed") == "1"
		transferNeedFollowup := c.FormValue("transfer_need_followup") == "1"
		followupNote := strings.TrimSpace(c.FormValue("followup_note"))

		if raw := strings.TrimSpace(c.FormValue("visit_scheduled_date")); raw != "" && nextVisit == "" {
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=date_year"))
		}
		// 95-288: 업무 기간(하루/여러 날). plan_present=1 일 때만 다룬다.
		_, _, planErr := parseASPlanPeriod(c)
		if planErr != "" {
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+planErr))
		}
		if raw := strings.TrimSpace(c.FormValue("complete_datetime")); raw != "" && as.CompleteDatetime == nil {
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=date_year"))
		}
		if raw := strings.TrimSpace(c.FormValue("visit_date")); as.ProcessType == model.ProcessTypeVisit && raw != "" && as.VisitDate == "" {
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=date_year"))
		}

		if formResult != "" && !model.IsSelectableActionResult(formResult) {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": actionErrMessage("result_not_allowed"), "code": "result_not_allowed"})
		}
		if posted, _ := c.Get("as_posted_sets").([]model.ASActionSet); len(posted) > 0 {
			for _, s := range posted {
				if strings.TrimSpace(s.ResultCode) == "" {
					h.keepPostedAsDraft(c, as, posted)
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=set_draft_"+strconv.Itoa(s.Seq)+"&focus_set="+strconv.Itoa(s.Seq)))
				}
				if code := model.ValidateActionSetWorkTime(s); code != "" {
					h.keepPostedAsDraft(c, as, posted)
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+code+"&focus_set="+strconv.Itoa(s.Seq)))
				}
			}
		}
		if kwErr := func() string {
			if strings.TrimSpace(c.FormValue("kw_manual")) == "" {
				return ""
			}
			if len(model.ParseKeywordTokens(c.FormValue("kw_manual")).Err) > 0 {
				return "keyword_manual"
			}
			return ""
		}(); kwErr != "" {
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+kwErr))
		}
		if formResult == model.ResultDone && h.workRepo != nil {
			if n, _ := h.workRepo.CountOpenSupport(id); n > 0 && c.FormValue("confirm_open_support") != "1" {
				return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=open_support&n="+strconv.Itoa(n)))
			}
		}
		if code := actionSaveMissingErr(as, formResult); code != "" {
			h.keepPostedAsDraft(c, as, posted)
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+code+focusSetQuery(fv)))
		}
		if code := causeRuleFor(causeCats)(as, causeCats); code != "" {
			h.keepPostedAsDraft(c, as, posted)
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+code+focusSetQuery(fv)))
		}
		partsOn, partRows, partsErr := h.collectASPartsForm(c)
		if partsErr != nil {
			c.Set("as_receipt_draft", as)
			c.Set("as_parts_http", http.StatusBadRequest)
			c.Set("as_parts_rows", partRows)
			c.Set("as_parts_enabled", true)
			c.Set("as_parts_msg", partsErr.Error())
			return h.Action(c)
		}
		if c.FormValue("parts_form") == "1" {
			if !partsOn {
				as.PartsUsed = ""
			} else if len(partRows) > 0 {
				as.PartsUsed = model.FormatPartsUsedSummary(partRows)
			}
			c.Set("as_parts_apply", partsOn)
			c.Set("as_parts_rows", partRows)
		}

		if formResult != "" {
			if formResult == model.ResultTransfer {
				if transferNeedFollowup {
					if followupNote == "" {
						return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=followup_note"))
					}
					transferDetail = model.TransferDetailFollowup
				} else {
					transferDetail = model.TransferDetailCompleted
				}
			}
			in := model.ActionApplyInput{
				ScheduleConfirmed:         scheduleConfirmed,
				TransferDetail:            transferDetail,
				ConfirmTarget:             confirmTarget,
				ConfirmContact:            confirmContact,
				CreateRevisitAfterConfirm: createRevisit,
				RevisitDate:               revisitDate,
				RevisitScheduleConfirmed:  revisitConfirmed,
			}
			applyIn = &in
			switch formResult {
			case model.ResultRevisit, model.ResultTemporary, model.ResultPartial:
				in.NextDate = firstNonEmpty(revisitDate, nextVisit)
			case model.ResultTransfer, model.ResultEscalation:
				in.NextDate = firstNonEmpty(confirmDate, nextVisit)
				as.TransferDetail = transferDetail
				as.ConfirmTarget = confirmTarget
				as.ConfirmContact = confirmContact
			default:
				in.NextDate = nextVisit
			}
			out, err := model.ApplyActionResult(as, in, time.Now())
			if err == nil {
				asActionSideEffectRuns++
			}
			if err != nil {
				switch err {
				case model.ErrRevisitReasonRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=revisit_reason"))
				case model.ErrRevisitDateRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=revisit_date"))
				case model.ErrTemporaryDateRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=temporary_date"))
				case model.ErrTransferDetailRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=transfer_detail"))
				case model.ErrConfirmDateRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=confirm_date"))
				case model.ErrConfirmTargetRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=confirm_target"))
				case model.ErrConfirmContactRequired:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=confirm_contact"))
				default:
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=action"))
				}
			}
			applyOut = out
			if formResult == model.ResultTransfer && transferDetail == model.TransferDetailFollowup {
				child := model.NewTransferFollowupReceipt(as, followupNote, time.Now())
				child.ReceivedBy = ctxString(c, "user_name")
				h.defaultAssigneeToSelf(c, child, as.OrgID) // 95-282: 원본이 미배정이면 저장 사용자
				if err := h.repo.Create(child); err != nil {
					return err
				}
				logUnassignedCreated(c, unassignedPathFollowup, child)
				followupChild = child
				if h.notices != nil {
					h.notices.Record(c, model.AssignNoticeSourceAS, child.ASID, child.AssignedTo, child.AssignedUserID, "", "")
				}
			}
		} else {
			as.RevisitReason = ""
			if nextVisit != "" {
				as.VisitScheduledDate = nextVisit
			}
			if model.IsASWorkflowStatus(as.Status) {
				as.Status = model.DeriveASWorkflowStatus(as.AssignedTo, as.AssignedUserID, as.ScheduleConfirmed)
			}
		}
	} else if model.IsASWorkflowStatus(as.Status) {
		as.Status = model.DeriveASWorkflowStatus(as.AssignedTo, as.AssignedUserID, as.ScheduleConfirmed)
	}

	// 95-282: 접수가 완료·종료가 되는 저장인데 담당자가 비어 있으면 조치 작업자(없으면 저장 사용자)로 채운다.
	h.fillAssigneeOnClose(c, as, c.FormValue("worker"))

	timeSpent := 0
	if canProcessAS(c) {
		timeSpent = h.actionDurationMin(as.ASID)
	}
	if err := h.repo.Update(as); err != nil {
		return err
	}
	if canProcessAS(c) && strings.TrimSpace(formResult) != "" {
		if _, code := h.persistPostedSets(c, as, true); code != "" {
			if code == "result_not_allowed" {
				return c.JSON(http.StatusBadRequest, map[string]string{"error": actionErrMessage(code), "code": code})
			}
			q := "err=" + code
			if strings.HasPrefix(code, "set_draft_") {
				q += "&focus_set=" + strings.TrimPrefix(code, "set_draft_")
			}
			return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, q))
		}
	}
	if formResult == model.ResultDone && c.FormValue("confirm_open_support") == "1" && h.workRepo != nil {
		if n, _ := h.workRepo.CountOpenSupport(id); n > 0 {
			h.workRepo.LogOpenSupportCompleteAllow(as.ASID, as.ASNumber, n)
		}
	}
	planStart, planEnd, _ := parseASPlanPeriod(c)
	h.applyASPlanPeriod(as, planStart, planEnd)
	h.syncASPlannedDailyTask(as.ASID)
	if h.wbRepo != nil {
		if daily, _ := h.wbRepo.GetTaskBySource(model.WBSourceAS, as.ASID); daily != nil {
			h.alignASDailyStart(daily, planStart)
			if err := savePostedActionSegments(c, h.wbRepo, daily); err != nil {
				if errors.Is(err, errSegShift) {
					return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=seg_shift"))
				}
				return err
			}
			if actual, _ := h.wbRepo.ListActualSegments(daily.TaskID); len(actual) > 0 {
				st, en, _ := model.EnvelopeFromPlanSegments(actual)
				st, en = model.ClockHHMM(st), model.ClockHHMM(en)
				day0 := firstNonEmpty(actual[0].WorkDate, daily.WorkDate)
				day1 := firstNonEmpty(actual[len(actual)-1].WorkDate, daily.WorkDate)
				if t, ok := parseFormDatetime(day0 + "T" + st); ok {
					if as.StartDatetime == nil || as.StartDatetime.IsZero() {
						as.StartDatetime = &t
					}
				}
				if t, ok := parseFormDatetime(day1 + "T" + en); ok {
					as.CompleteDatetime = &t
				}
				_ = h.repo.Update(as)
			}
		}
	}
	if err := h.applyPostedASAssets(c, as); err != nil {
		return redirectASSplitErr(c, asOpenHref(as.ASID), err)
	}
	if affIn.Present && canProcessAS(c) {
		if err := h.repo.ReplaceAffectedAssets(as.ASID, currentUserID(c), affIn.IDs, affIn.Labels); err != nil {
			return err
		}
	}
	if err := h.finishASSplitProgress(c, as); err != nil {
		return err
	}
	if h.notices != nil {
		h.notices.Record(c, model.AssignNoticeSourceAS, as.ASID, as.AssignedTo, as.AssignedUserID, prevTo, prevUID)
	}
	h.saveKeywordChecks(c, as.ASID, model.KWFieldAction)
	h.applyNewKeywordChips(c, as.ASID)
	_ = h.applyManualKeywords(c, as.ASID)
	var procID string
	applyN, applySkips := 0, []string(nil)
	if canProcessAS(c) {
		procID, _ = h.appendActionProcess(c, as, formResult, prepNotes, timeSpent)
		h.applyASPartsSave(c, as.ASID, procID)
		applyN, applySkips = h.applyActionCopies(c, as, formResult, prepNotes, timeSpent, applyIn)
		if applyOut != nil {
			workTo, workUID := resolveAssigneeFormFields(c, h.userRepo,
				"work_assigned_to_code", "work_assigned_to_custom", "work_assigned_to")
			for _, d := range applyOut.WorkItems {
				aTo, aUID := d.AssignedTo, d.AssignedUserID
				if strings.TrimSpace(aTo) == "" && strings.TrimSpace(aUID) == "" {
					aTo, aUID = workTo, workUID
				}
				item := &model.ASWorkItem{
					ASID:              as.ASID,
					WorkKind:          d.WorkKind,
					ScheduledDate:     d.ScheduledDate,
					ScheduleConfirmed: d.ScheduleConfirmed,
					ConfirmTarget:     d.ConfirmTarget,
					ConfirmContact:    d.ConfirmContact,
					AssignedTo:        aTo,
					AssignedUserID:    aUID,
					Notes:             d.Notes,
					Status:            "open",
				}
				if err := h.workRepo.Create(item); err == nil && h.wbRepo != nil {
					_ = h.wbRepo.SyncASWorkDailyTask(item)
				}
			}
		}
	}
	h.rebuildDictKeywordLinks(as.ASID)
	if followupChild != nil {
		h.rebuildDictKeywordLinks(followupChild.ASID)
	}
	loc := asOpenHref(id)
	q := url.Values{}
	if followupChild != nil {
		loc = asOpenHref(followupChild.ASID)
		q.Set("ok", "이관 후속 접수를 만들었습니다")
	} else {
		if canIssueASReportStatus(as.Status) {
			q.Set("report", "1")
		}
		if model.ShowsASCauseReport(formResult) && strings.TrimSpace(as.CauseDetail) == "" {
			q.Set("warn", "cause_report")
		}
	}
	if len(affIn.Skipped) > 0 {
		q.Set("aff_skip", strconv.Itoa(len(affIn.Skipped)))
	}
	if applyN > 0 {
		q.Set("apply_n", strconv.Itoa(applyN))
	}
	if len(applySkips) > 0 {
		q.Set("apply_skip", strings.Join(applySkips, " | "))
	}
	if len(q) > 0 {
		loc += "?" + q.Encode()
	}
	return c.Redirect(http.StatusSeeOther, loc)
}

// actionSaveMissingErr 부록 A.2: 조치 저장 시 조치내용·근무구분·원인분류·처리유형 필수.
// 결과코드가 있으면 조치내용 공백은 action_required (완료만 빠져 있던 구멍).
func actionSaveMissingErr(as *model.ASReceipt, formResult string) string {
	if as == nil {
		return ""
	}
	action := strings.TrimSpace(as.ActionTaken)
	saving := action != "" || strings.TrimSpace(formResult) != ""
	if strings.TrimSpace(formResult) != "" && action == "" {
		return "action_required"
	}
	if !saving {
		return ""
	}
	switch as.WorkPlace {
	case model.WorkPlaceOffice, model.WorkPlaceField:
	default:
		return "work_place"
	}
	if strings.TrimSpace(as.ProcessType) == "" {
		return "process_type"
	}
	if as.ProcessType == model.ProcessTypeUndetermined {
		if strings.TrimSpace(as.ProcessTypeReason) == "" {
			return "process_type_reason"
		}
	} else if !model.ProcessTypeAllowed(as.WorkPlace, as.ProcessType) {
		return "process_type_mismatch"
	}
	if as.ProcessType == model.ProcessTypeVisit && strings.TrimSpace(as.VisitDate) == "" {
		return "work_date_required"
	}
	return ""
}

func causeRuleFor(cats []model.CauseCategory) func(*model.ASReceipt, []model.CauseCategory) string {
	if model.CauseCatalogEmpty(cats) {
		return causeCatFreeInputErr
	}
	return actionCauseCatMissingErr
}

func causeCatFreeInputErr(as *model.ASReceipt, _ []model.CauseCategory) string {
	if as == nil {
		return ""
	}
	action := strings.TrimSpace(as.ActionTaken)
	saving := action != "" || strings.TrimSpace(as.ResultCode) != ""
	if !saving {
		return ""
	}
	if !model.CauseCatCustomOK(as.CauseCat1Custom) {
		return "cause_cat1_input"
	}
	return ""
}

func actionCauseCatMissingErr(as *model.ASReceipt, cats []model.CauseCategory) string {
	if as == nil {
		return ""
	}
	action := strings.TrimSpace(as.ActionTaken)
	saving := action != "" || strings.TrimSpace(as.ResultCode) != ""
	if !saving {
		return ""
	}
	if strings.TrimSpace(as.CauseCat1) == "" {
		return "cause_cat1"
	}
	if as.CauseCat1 == model.CauseCatCustom {
		if !model.CauseCatCustomOK(as.CauseCat1Custom) {
			return "cause_cat1_custom"
		}
		return ""
	}
	if strings.TrimSpace(as.CauseCat2) == "" {
		return "cause_cat2"
	}
	if model.CauseCat2HasChildren(cats, as.CauseCat2) && strings.TrimSpace(as.CauseCat3) == "" {
		return "cause_cat3"
	}
	return ""
}

func attachErrMessage(raw string) string {
	s := strings.TrimSpace(raw)
	switch s {
	case "attach_forbidden":
		return "권한이 없습니다"
	case "attach_file":
		return "파일이 필요합니다"
	case "attach_photo_max":
		return "사진은 최대 3장입니다"
	case "attach_closed":
		return "완료·종료 건은 읽기 전용입니다. 관리자는 수정 잠금 해제 후 이용하세요"
	case "attach_not_image":
		return "조치 사진은 이미지만 올릴 수 있습니다"
	case "권한이 없습니다", "파일이 필요합니다":
		return s
	}
	if strings.Contains(s, "최대") && strings.Contains(s, "장") {
		return "사진은 최대 3장입니다"
	}
	if strings.Contains(s, "이미지만") {
		return "조치 사진은 이미지만 올릴 수 있습니다"
	}
	if strings.Contains(s, "읽기 전용") {
		return s
	}
	if strings.Contains(s, "파일은 20MB") || strings.Contains(s, "이미지") {
		return s
	}
	if strings.Contains(s, "까지 올릴 수 있습니다") {
		return s
	}
	if strings.Contains(s, "동영상은 한 건에") {
		return s
	}
	return ""
}

func asShowOK(ok string) string {
	switch strings.TrimSpace(ok) {
	case "report_saved":
		return "저장했습니다"
	case "project":
		return "사업을 연결했습니다"
	default:
		return ok
	}
}

func actionErrMessageWithSupport(code string, n int) string {
	if strings.TrimSpace(code) == "open_support" {
		if n < 1 {
			n = 1
		}
		return model.OpenSupportWarnMessage(n)
	}
	return actionErrMessage(code)
}

func actionErrMessage(code string) string {
	code = strings.TrimSpace(code)
	if strings.HasPrefix(code, "set_draft_") {
		n := strings.TrimPrefix(code, "set_draft_")
		return "조치 " + n + "이(가) 임시 저장 상태입니다. 결과를 선택해 주세요"
	}
	if code == "set_draft" {
		return "임시 저장 상태인 조치가 있습니다. 결과를 선택해 주세요"
	}
	switch code {
	case "move_reason":
		return "행정/지원으로 옮기려면 사유를 입력하세요."
	case "move_done":
		return "이미 행정/지원으로 옮긴 접수입니다."
	case "move_admin":
		return "행정/지원으로 옮길 수 없습니다."
	case "action_na_reason":
		return "해당 없음이면 사유를 입력하세요."
	case "action_short":
		return "조금 더 적어 주시겠습니까?"
	case "affected_limit":
		return "영향 장비는 자산 20개, 직접 입력 20줄까지입니다. 입력한 값은 그대로 두었습니다."
	case "affected_label":
		return "영향 장비 직접 입력은 항목당 80자 이내로 적어 주세요. 입력한 값은 그대로 두었습니다."
	case "affected_customer":
		return "이 접수 고객의 자산만 영향 장비로 고를 수 있습니다. 입력한 값은 그대로 두었습니다."
	case "work_place":
		return "근무구분(내근/외근)을 선택하세요."
	case "cause_type":
		return "원인분류를 선택하세요."
	case "cause_cat1":
		return "1차 분류를 선택하세요."
	case "cause_cat1_input":
		return "1차 분류를 입력하세요."
	case "cause_cat2":
		return "2차 분류를 선택하세요."
	case "cause_cat3":
		return "3차 분류를 선택하세요."
	case "cause_cat1_custom":
		return "대상 장비 구분을 직접 입력하세요."
	case "cause_cat1_custom_len":
		return "대상 장비 구분은 40자까지입니다."
	case "extra_sites_max":
		return "사이트는 최대 20곳입니다."
	case "process_type":
		return "처리유형을 선택하세요."
	case "process_type_reason":
		return "처리유형이 미정이면 사유를 입력하세요."
	case "process_type_mismatch":
		return "근무구분에 맞는 처리유형을 선택하세요."
	case "visit_date", "work_date_required":
		return "작업일을 입력하세요."
	case "plan_date_order":
		return "업무 종료일이 시작일보다 앞입니다."
	case "plan_end_required":
		return "여러 날 업무는 종료일을 입력하세요."
	case "plan_date_year":
		return "업무 시작일·종료일의 연도를 확인하세요."
	case "result_not_allowed":
		return "완료 · 추가 조치 필요 · 이관만 선택할 수 있습니다."
	case "work_time_pair":
		return "업무 시작 시간과 작업 시간을 함께 입력하세요"
	case "work_time_midnight":
		return "작업이 자정을 넘을 수 없습니다"
	case "leave_before_end":
		return "철수 시간은 완료 시간 이후여야 합니다"
	case "leave_time_step", "start_time_step", "duration_step":
		return "시간은 10분 단위로 입력하세요"
	case "leave_time_required":
		return "외근에서 철수 시간을 직접 입력하세요"
	case "keyword_manual":
		return "키워드 직접 입력을 확인하세요"
	case "seg_shift":
		return "끼워 넣은 업무의 실제 시간이 다음 구간과 겹칩니다. 후속 구간을 조정할까요?"
	case "seg_merge":
		return "이 업무는 여러 구간으로 나뉘어 있습니다. 방문 시간을 바꾸면 구간이 하나로 합쳐집니다"
	case "seg_date":
		return "사람별 구간이 있는 업무의 날짜를 옮기면 공통 구간 1개로 합칩니다"
	case "time_spent":
		return "소요시간은 일일 업무 등록에서 입력합니다."
	case "revisit_date":
		return "재방문·추가조치 시 방문예정일자를 입력하세요."
	case "revisit_reason":
		return "재방문 사유를 입력하세요."
	case "temporary_date":
		return "임시조치 시 방문예정일자를 입력하세요."
	case "transfer_detail":
		return "이관 시 「추가 조치 필요」 여부를 확인하세요."
	case "followup_note":
		return "이관 후 추가 조치가 있으면 「추가 접수 내용」을 입력하세요."
	case "confirm_date":
		return "우리 팀 추가 작업 시 확인예정일자를 입력하세요."
	case "confirm_target":
		return "확인대상자를 입력하세요."
	case "confirm_contact":
		return "연락처를 입력하세요."
	case "hold_reason":
		return "대기 사유를 입력하세요."
	case "hold_next":
		return "대기 후속(조치/이관/접수취소)을 선택하세요."
	case "result_code":
		return "처리결과코드를 선택하세요."
	case "action_required":
		return "조치내용을 입력하세요"
	case "date_year":
		return "날짜 연도는 2000~2100 사이여야 합니다."
	case "schedule_date":
		return "일정 확정 시 예정업무일을 먼저 입력하세요."
	case errAssigneeRequired:
		return "처리담당자를 선택하세요"
	default:
		return code
	}
}

func filterSelectableProcessTypes(codes []model.Code) []model.Code {
	var out []model.Code
	for _, c := range codes {
		switch c.CodeValue {
		case model.ProcessTypeRemote, model.ProcessTypeVisit, model.ProcessTypeInquiry, model.ProcessTypeUndetermined:
			out = append(out, c)
		}
	}
	return out
}

func causeCategoriesJSON(list []model.CauseCategory) template.JS {
	if list == nil {
		list = []model.CauseCategory{}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return template.JS(b)
}

func actionWarnMessage(code string) string {
	switch strings.TrimSpace(code) {
	case "cause_report":
		return "장애원인이 비어 있습니다. 지금은 저장했고, 보고서 발급 때 다시 필요합니다."
	default:
		return ""
	}
}

func asConclusionDraft(as *model.ASReceipt, processes []model.ASProcess) string {
	return model.ASConclusionDraftFrom(as, processes)
}

func (h *ASHandler) actionDurationMin(asID string) int {
	if h.wbRepo != nil {
		if t, _ := h.wbRepo.GetTaskBySource(model.WBSourceAS, asID); t != nil {
			return model.NormalizeDurationMin(t.DurationMin)
		}
	}
	return model.NormalizeDurationMin(0)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func actionResultLabel(code string) string {
	return model.ActionResultLabel(code)
}

// appendActionProcess 조치 폼 저장 내용을 처리 이력으로 남긴다. 회차별 결과·사유는 컬럼에 보존한다.
func (h *ASHandler) appendActionProcess(c echo.Context, as *model.ASReceipt, result, prepNotes string, timeSpent int) (string, error) {
	action := strings.TrimSpace(as.ActionTaken)
	result = strings.TrimSpace(result)
	if action == "" && result == "" {
		return "", nil
	}
	content := action
	if content == "" {
		content = model.ActionResultLabel(result)
		if content == "" {
			content = "조치 저장"
		}
	}
	waitReason := strings.TrimSpace(as.HoldReason)
	if waitReason == "" {
		waitReason = strings.TrimSpace(as.RevisitReason)
	}
	nextDate := strings.TrimSpace(as.VisitScheduledDate)
	notesParts := []string{}
	if lbl := model.ActionResultLabel(result); lbl != "" {
		notesParts = append(notesParts, "결과:"+lbl)
	}
	if result == model.ResultTransfer {
		if d := model.TransferDetailLabel(as.TransferDetail); d != "" {
			notesParts = append(notesParts, "이관:"+d)
		}
	}
	if nextDate != "" && (result == model.ResultRevisit || result == model.ResultTransfer || result == model.ResultPartial || result == model.ResultHold) {
		label := "다음예정일"
		if result == model.ResultTransfer && as.TransferDetail == model.TransferDetailWaiting {
			label = "확인예정일"
		}
		notesParts = append(notesParts, label+":"+nextDate)
	}
	if as.ConfirmTarget != "" {
		notesParts = append(notesParts, "확인대상:"+as.ConfirmTarget)
	}
	if waitReason != "" {
		notesParts = append(notesParts, "사유:"+waitReason)
	}
	if prepNotes != "" {
		notesParts = append(notesParts, "준비:"+prepNotes)
	}
	if posted, _ := c.Get("as_posted_sets").([]model.ASActionSet); len(posted) > 0 {
		last := posted[len(posted)-1]
		if lv := last.LeaveDisplay(); lv != "" {
			notesParts = append(notesParts, lv)
		}
	}
	worker := strings.TrimSpace(as.AssignedTo)
	p := &model.ASProcess{
		ASID:            as.ASID,
		Worker:          worker,
		WorkType:        as.ProcessType,
		CauseType:       as.CauseType,
		WorkContent:     content,
		PartsUsed:       as.PartsUsed,
		Notes:           strings.Join(notesParts, " · "),
		ResultCode:      result,
		TransferDetail:  as.TransferDetail,
		NextActionDate:  nextDate,
		WaitReason:      waitReason,
		PrepNotes:       prepNotes,
		TimeSpent:       timeSpent,
		ProcessDatetime: time.Now(),
	}
	h.stampActedBy(c, p, as)
	if err := h.processRepo.Create(p); err != nil {
		return "", err
	}
	return p.ProcessID, nil
}

func (h *ASHandler) stampActedBy(c echo.Context, p *model.ASProcess, as *model.ASReceipt) {
	if p == nil {
		return
	}
	p.ActedByUserID = strings.TrimSpace(ctxString(c, "user_id"))
	p.ActedByName = strings.TrimSpace(ctxString(c, "user_name"))
	if p.ActedByName == "" {
		p.ActedByName = strings.TrimSpace(ctxString(c, "username"))
	}
	owner, ownerUID := "", ""
	if as != nil {
		owner, ownerUID = strings.TrimSpace(as.AssignedTo), strings.TrimSpace(as.AssignedUserID)
	}
	p.OnBehalf = owner != "" && !isSelfAssign(p.ActedByUserID, p.ActedByName, ctxString(c, "username"), ownerUID, owner, "")
}

func sessionOwnsAS(c echo.Context, as *model.ASReceipt) bool {
	if as == nil {
		return true
	}
	if strings.TrimSpace(as.WorkGroupID) != "" && memberOfGroup(c, as.WorkGroupID) {
		return true
	}
	if strings.TrimSpace(as.AssignedTo) == "" && strings.TrimSpace(as.AssignedUserID) == "" {
		return currentRole(c) == model.RoleSupport
	}
	return isSelfAssign(ctxString(c, "user_id"), ctxString(c, "user_name"), ctxString(c, "username"), as.AssignedUserID, as.AssignedTo, "")
}

// Hold 보류 처리 — 후속(조치/이관/접수취소) 선택 후 사유 입력
func (h *ASHandler) Hold(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	next := strings.TrimSpace(c.FormValue("hold_next_action"))
	switch next {
	case "action", "transfer", "cancel":
	default:
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=hold_next"))
	}
	reason := strings.TrimSpace(c.FormValue("hold_reason"))
	if reason == "" {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=hold_reason"))
	}
	if err := h.repo.SetHold(id, reason, next); err != nil {
		return err
	}
	as.Status = "hold"
	as.HoldReason = reason
	as.HoldNextAction = next
	_, _ = h.appendActionProcess(c, as, model.ResultHold, "", h.actionDurationMin(id))
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// ReleaseHold 보류 삭제(해제) → 필드 기준 워크플로 상태 복귀
func (h *ASHandler) ReleaseHold(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if as.Status != "hold" {
		return c.Redirect(http.StatusSeeOther, asOpenHref(id))
	}
	if err := h.repo.ReleaseHold(id); err != nil {
		return err
	}
	redir := c.FormValue("redirect")
	if redir == "" {
		redir = c.QueryParam("redirect")
	}
	if redir == "list" {
		return c.Redirect(http.StatusSeeOther, "/as?status=hold")
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// Transfer 이관 처리
func (h *ASHandler) Transfer(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	if err := h.repo.SetTransfer(id); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// CompleteTransfer 이관 건 완료 (결과코드 + 완료일)
func (h *ASHandler) CompleteTransfer(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	resultCode := strings.TrimSpace(c.FormValue("result_code"))
	completeDate := strings.TrimSpace(c.FormValue("complete_date"))
	if resultCode == "" {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err=result_code"))
	}
	if err := h.repo.CompleteTransfer(id, resultCode, completeDate); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

// Cancel 접수취소
func (h *ASHandler) Cancel(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	as, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, id, "action")
	}
	cancelDate := strings.TrimSpace(c.FormValue("cancel_date"))
	if err := h.repo.SetCancelled(id, cancelDate); err != nil {
		return err
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(id))
}

func receiptCreateErrQuery(err error) string {
	if errors.Is(err, model.ErrAppDateYear) {
		return "date_year"
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") {
		return url.QueryEscape("접수번호가 중복되었습니다. 다시 등록해 주세요.")
	}
	if strings.Contains(msg, "foreign key") {
		return url.QueryEscape("선택한 기관 또는 자산이 유효하지 않습니다.")
	}
	return url.QueryEscape("접수 저장에 실패했습니다.")
}

func parseFormDatetime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, f := range []string{"2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			if !model.AppDateYearOK(t) {
				return time.Time{}, false
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func (h *ASHandler) AddProcess(c echo.Context) error {
	if !canProcessAS(c) {
		return echo.ErrForbidden
	}
	asID := c.Param("id")
	asRow, err := h.asWritable(c, asID)
	if err != nil {
		return err
	}
	timeSpent, _ := strconv.Atoi(c.FormValue("time_spent"))
	if timeSpent <= 0 {
		timeSpent = h.actionDurationMin(asID)
	}
	p := &model.ASProcess{
		ASID:        asID,
		Worker:      c.FormValue("worker"),
		WorkType:    c.FormValue("work_type"),
		WorkContent: strings.TrimSpace(c.FormValue("work_content")),
		PartsUsed:   c.FormValue("parts_used"),
		TimeSpent:   timeSpent,
		Notes:       c.FormValue("notes"),
	}
	na := c.FormValue("action_na") == "1"
	resolved, code := model.ResolveActionContent(p.WorkContent, na, strings.TrimSpace(c.FormValue("action_na_reason")))
	if code != "" {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(asID, "err="+code))
	}
	if model.ActionContentTooShort(resolved) && c.FormValue("action_short_ok") != "1" {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(asID, "err="+model.ActionErrShort))
	}
	p.WorkContent = resolved
	if t, ok := parseFormDatetime(c.FormValue("process_datetime")); ok {
		p.ProcessDatetime = t
	} else {
		p.ProcessDatetime = time.Now()
	}
	if strings.TrimSpace(p.Worker) == "" && strings.TrimSpace(asRow.AssignedTo) != "" {
		p.Worker = asRow.AssignedTo
	}
	h.stampActedBy(c, p, asRow)
	if err := h.processRepo.Create(p); err != nil {
		return err
	}
	h.rebuildDictKeywordLinks(asID)
	return c.Redirect(http.StatusSeeOther, asOpenHref(asID))
}

// Reopen 완료된 접수를 같은 증상으로 다시 접수한다.
// 완료 건을 되돌리지 않고 새 접수번호를 발급해 원 접수와 이어 둔다.
func (h *ASHandler) Reopen(c echo.Context) error {
	if !canReceiveAS(c) {
		return echo.ErrForbidden
	}
	id := c.Param("id")
	src, err := h.asWritable(c, id)
	if err != nil {
		return err
	}
	if !model.CanReopenAS(src.Status) {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+url.QueryEscape("완료·종료된 건만 재접수할 수 있습니다")))
	}
	reason := strings.TrimSpace(c.FormValue("reopen_reason"))
	if reason == "" {
		return c.Redirect(http.StatusSeeOther, asOpenHrefQuery(id, "err="+url.QueryEscape("재접수 사유를 입력하세요")))
	}

	as := model.NewReopenReceipt(src, reason, time.Now())
	as.ReceivedBy = ctxString(c, "user_name")
	if ch := strings.TrimSpace(c.FormValue("receipt_channel")); ch != "" {
		as.ReceiptChannel = ch
	}
	if sym := strings.TrimSpace(c.FormValue("symptom")); sym != "" {
		as.Symptom = sym
	}
	if u := strings.TrimSpace(c.FormValue("urgency")); u != "" {
		as.Urgency = u
	}
	if code := strings.TrimSpace(c.FormValue("assigned_to_code")); code != "" {
		if u, _ := h.userRepo.GetByID(code); u != nil {
			as.AssignedUserID = u.UserID
			as.AssignedTo = pickerDisplayName(*u)
		}
	}
	as.VisitScheduledDate = normalizeVisitDate(c.FormValue("visit_scheduled_date"))
	as.ScheduleConfirmed = model.SyncScheduleConfirmed(as.VisitScheduledDate)
	h.defaultAssigneeToSelf(c, as, src.OrgID) // 95-282: 원본이 미배정이면 저장 사용자

	if err := h.repo.Create(as); err != nil {
		return err
	}
	logUnassignedCreated(c, unassignedPathReopen, as)
	h.rebuildDictKeywordLinks(as.ASID)
	// 원 접수에도 재접수 사실을 이력으로 남긴다.
	h.appendReopenProcess(src, as, reason, c)
	return c.Redirect(http.StatusSeeOther, asOpenHref(as.ASID))
}

func (h *ASHandler) appendReopenProcess(src, as *model.ASReceipt, reason string, c echo.Context) {
	worker := ctxString(c, "user_name")
	_ = h.processRepo.Create(&model.ASProcess{
		ASID:            src.ASID,
		ProcessDatetime: time.Now(),
		Worker:          worker,
		Notes:           fmt.Sprintf("동일 증상 재접수 — %s (사유: %s)", as.ASNumber, reason),
	})
}

// DeleteProcess 처리(조치) 이력 삭제 — 관리자만 (완료·종료는 잠금 해제 필요)
func (h *ASHandler) DeleteProcess(c echo.Context) error {
	if !isAdminRole(c) {
		return echo.ErrForbidden
	}
	asID := c.Param("id")
	processID := c.Param("process_id")
	as, err := h.asWritable(c, asID)
	if err != nil {
		return err
	}
	if isASClosedStatus(as.Status) && !h.canModifyAS(c, as) {
		return h.redirectLocked(c, asID, "action")
	}
	if err := h.processRepo.DeleteByASAndID(asID, processID); err != nil {
		if err == sql.ErrNoRows {
			return echo.ErrNotFound
		}
		return err
	}
	return c.Redirect(http.StatusSeeOther, asOpenHref(asID))
}

// APIHistory 기관별 과거(완료) AS 이력 JSON
func (h *ASHandler) APIHistory(c echo.Context) error {
	customerID := c.Param("customer_id")
	exclude := c.QueryParam("exclude")
	items, err := h.repo.ListPastHistory(customerID, exclude, 50)
	if err != nil {
		return err
	}
	if items == nil {
		items = []model.ASHistoryItem{}
	}
	return c.JSON(http.StatusOK, items)
}

// APIAssetHistory 자산별 AS 이력 JSON
func (h *ASHandler) APIAssetHistory(c echo.Context) error {
	assetID := c.Param("asset_id")
	exclude := c.QueryParam("exclude")
	items, err := h.repo.ListHistoryByAsset(assetID, exclude, 50)
	if err != nil {
		return err
	}
	if items == nil {
		items = []model.ASHistoryItem{}
	}
	if h.workRepo != nil && strings.TrimSpace(assetID) != "" {
		extra, err := h.workRepo.ListFactoryRepairByAsset(assetID, exclude, 50)
		if err == nil && len(extra) > 0 {
			items = append(extra, items...)
		}
	}
	return c.JSON(http.StatusOK, items)
}

func (h *ASHandler) StatsDashboard(c echo.Context) error {
	role := currentRole(c)
	uid := currentUserID(c)
	keys := assigneeKeys(c)

	mineUserID := ""
	var mineKeys []string
	personal := false
	if role == "tech" {
		personal = true
		mineUserID = uid
		mineKeys = keys
	}

	var stats *model.ASStats
	if personal {
		allStats, _ := h.repo.DashboardStats("", nil)
		mineStats, _ := h.repo.DashboardStats(uid, keys)
		stats = &model.ASStats{
			TotalReceived:   allStats.TotalReceived,
			InProgress:      mineStats.InProgress,
			Completed:       mineStats.Completed,
			Overdue:         mineStats.Overdue,
			TodayReceived:   mineStats.TodayReceived,
			WeekReceived:    mineStats.WeekReceived,
			WeekCompleted:   mineStats.WeekCompleted,
			VisitPast:       mineStats.VisitPast,
			VisitDoneOpen:   mineStats.VisitDoneOpen,
			VisitToday:      mineStats.VisitToday,
			VisitUpcoming:   mineStats.VisitUpcoming,
			TransferOverdue: mineStats.TransferOverdue,
		}
	} else {
		stats, _ = h.repo.DashboardStats("", nil)
	}

	listStatus := c.QueryParam("status")
	if listStatus == "" {
		listStatus = "open"
	}
	filterStatus := listStatus
	if listStatus == "all" {
		filterStatus = ""
	}
	sort, dir := parseASSort(c)
	page, _ := strconv.Atoi(c.QueryParam("page"))
	if page < 1 {
		page = 1
	}
	items, listTotal, _ := h.repo.ListFiltered(currentOrg(c), filterStatus, "", mineUserID, mineKeys, sort, dir, page, 20)
	listTotalPages := (listTotal + 19) / 20
	listBase := asStatsListBaseQuery(listStatus, sort, dir)
	listQ := asListQuerySuffix(listBase)

	title := "AS 현황"
	if personal {
		title = "내 AS 현황"
	}

	causeCounts, _ := h.repo.CountCauseCat1(currentOrg(c))
	// 95-201 영향 장비가 있는 접수(기간·조직 필터). 접수 건수 집계는 바꾸지 않는다.
	affFrom, affTo := strings.TrimSpace(c.QueryParam("aff_from")), strings.TrimSpace(c.QueryParam("aff_to"))
	if _, e := time.Parse("2006-01-02", affFrom); e != nil {
		affFrom = ""
	}
	if _, e := time.Parse("2006-01-02", affTo); e != nil {
		affTo = ""
	}
	affStat, _ := h.repo.AffectedStats(affFrom, affTo, currentOrg(c))
	return c.Render(http.StatusOK, "as/stats.html", map[string]interface{}{
		"Title": title, "Active": NavASStats,
		"Stats":        stats,
		"CauseCat1":    causeCounts,
		"AffectedStat": affStat, "AffFrom": affFrom, "AffTo": affTo,
		"Personal":    personal,
		"DisplayName": ctxString(c, "user_name"),
		"Role":        role,
		"Items":       items, "Total": listTotal,
		"Page": page, "TotalPages": listTotalPages,
		"ListStatus": listStatus,
		"Sort":       sort, "Dir": dir,
		"SortLinks":  asListSortLinks("/as/stats", listBase, sort, dir),
		"SortSelect": sortSelectOptions(asListSortCols(), asSortHrefStrings(asListSortLinks("/as/stats", listBase, sort, dir)), sort, dir),
		"PrevURL":    asPageURL("/as/stats", listBase, page-1),
		"NextURL":    asPageURL("/as/stats", listBase, page+1),
		"ListPath":   "/as/stats", "ListQ": listQ,
	})
}
