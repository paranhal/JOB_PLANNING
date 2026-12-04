package handler

import (
	"net/http"
	"strings"

	"customer-support/internal/model"
	"customer-support/internal/repository"

	"github.com/labstack/echo/v4"
)

func statsOrgFilter(c echo.Context, f model.StatsMeetingFilter) model.StatsMeetingFilter {
	f.OrgID = currentOrg(c)
	return f
}

func loginRole(c echo.Context) string {
	return model.NormalizeRole(ctxString(c, "role"))
}

func currentRole(c echo.Context) string {
	role := loginRole(c)
	if v := strings.TrimSpace(ctxString(c, "sim_role")); v != "" {
		role = model.NormalizeRole(v)
	}
	return role
}

func currentPerms(c echo.Context) []string {
	if v := c.Get("sim_permissions"); v != nil {
		if p, ok := v.([]string); ok {
			return p
		}
	}
	if v := c.Get("permissions"); v != nil {
		if p, ok := v.([]string); ok {
			return p
		}
	}
	return model.EffectivePermissions(currentRole(c), "")
}

func hasPerm(c echo.Context, key string) bool {
	role := currentRole(c)
	key = model.CanonicalPerm(key)
	if (key == model.PermSelfLeave || key == model.PermSelfApproval) && role != "" && role != model.RoleTester {
		return true
	}
	if role == model.RoleVisionAdmin {
		return true
	}
	if role == model.RoleOrgAdmin {
		if !orgAdminInHome(c) {
			return strings.HasSuffix(key, ".view")
		}
		a := model.PermAccess(role, key)
		return a == model.AccessFull || a == model.AccessOwn || a == model.AccessView
	}
	stored := currentPerms(c)
	if model.HasPermission(stored, key) {
		return true
	}
	if len(stored) > 0 {
		return false
	}
	a := model.PermAccess(role, key)
	return a == model.AccessFull || a == model.AccessOwn || a == model.AccessView
}

func orgAdminInHome(c echo.Context) bool {
	view := currentOrg(c)
	if view == repository.OrgAll {
		return false
	}
	home := strings.TrimSpace(ctxString(c, "sim_org_id"))
	if home == "" {
		home = strings.TrimSpace(ctxString(c, "org_id"))
	}
	if home == "" {
		return true
	}
	return view == home
}

func isAdminRole(c echo.Context) bool {
	return model.IsAdminGrade(currentRole(c))
}

func isVisionRole(c echo.Context) bool {
	return currentRole(c) == model.RoleVisionAdmin
}

func isTechRole(c echo.Context) bool {
	return currentRole(c) == model.RoleTech
}

func isReceiptRole(c echo.Context) bool {
	return currentRole(c) == model.RoleSupport
}

func isOfficeRole(c echo.Context) bool {
	return currentRole(c) == model.RoleSupport
}

func isReadOnly(c echo.Context) bool {
	if currentRole(c) == model.RoleCLevel {
		return true
	}
	v, _ := c.Get("is_readonly").(bool)
	return v
}

// canActForOthers 자기 조직 건을 대신 입력할 수 있는가. vision_admin · 홈조직 org_admin · 자기 조직 support.
func canActForOthers(c echo.Context) bool {
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	switch currentRole(c) {
	case model.RoleVisionAdmin:
		return true
	case model.RoleOrgAdmin:
		return orgAdminInHome(c)
	case model.RoleSupport:
		return orgAdminInHome(c)
	default:
		return false
	}
}

func groupIDMap(c echo.Context, key string) map[string]bool {
	v := c.Get(key)
	if m, ok := v.(map[string]bool); ok {
		return m
	}
	return nil
}

func leaderOfGroup(c echo.Context, groupID string) bool {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return false
	}
	return groupIDMap(c, "leader_group_ids")[groupID]
}

func memberOfGroup(c echo.Context, groupID string) bool {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return false
	}
	if groupIDMap(c, "member_group_ids")[groupID] {
		return true
	}
	return leaderOfGroup(c, groupID)
}

func canActForGroupWork(c echo.Context, groupID string) bool {
	if canActForOthers(c) {
		return true
	}
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	return leaderOfGroup(c, groupID)
}

func requiresAssigneeChoice(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	switch currentRole(c) {
	case model.RoleOrgAdmin, model.RoleSupport:
		return true
	default:
		return false
	}
}

func isSalesRole(c echo.Context) bool {
	return currentRole(c) == model.RoleSales
}

func canViewSales(c echo.Context) bool {
	return hasPerm(c, model.PermSalesView) || hasPerm(c, model.PermSalesActView)
}

// canEditSalesActivity §39.5 · §37.3 — 본인 등록은 본인, 남의 것은 관리자·행정만.
func canEditSalesActivity(c echo.Context, createdBy string) bool {
	if !canWriteSales(c) || isReadOnly(c) {
		return false
	}
	if isAdminRole(c) || isOfficeRole(c) {
		return true
	}
	return assigneeIsMine(c, createdBy, "")
}

func canWriteSalesDeal(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	if currentRole(c) == model.RoleVisionAdmin || (currentRole(c) == model.RoleOrgAdmin && orgAdminInHome(c)) {
		return true
	}
	return model.PermAccess(currentRole(c), model.PermSalesCreate) == model.AccessFull
}

func canWriteSales(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	return hasPerm(c, model.PermSalesCreate) || hasPerm(c, model.PermSalesActCreate)
}

func canSeeMargin(c echo.Context) bool {
	return model.CanSeeMargin(currentRole(c))
}

func canDeleteSales(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	if currentRole(c) == model.RoleVisionAdmin || (currentRole(c) == model.RoleOrgAdmin && orgAdminInHome(c)) {
		return true
	}
	return model.PermAccess(currentRole(c), model.PermSalesDelete) == model.AccessFull
}

// canDeleteThisSales D-47 · §53.4.1. 관리자 또는 등록자 본인. created_by 가 비면 관리자만.
func canDeleteThisSales(c echo.Context, p *model.SalesProject) bool {
	if isReadOnly(c) {
		return false
	}
	if currentRole(c) == model.RoleVisionAdmin || (currentRole(c) == model.RoleOrgAdmin && orgAdminInHome(c)) {
		return true
	}
	if model.PermAccess(currentRole(c), model.PermSalesDelete) != model.AccessFull {
		return false
	}
	if p == nil {
		return false
	}
	creator := strings.TrimSpace(p.CreatedByUserID)
	if creator == "" {
		return false
	}
	return creator == strings.TrimSpace(currentUserID(c))
}

// isSuspendedRole 옵저버는 쓰기 메뉴·작업 제한(조회·계정만)
func isSuspendedRole(c echo.Context) bool {
	return isReadOnly(c)
}

func canEditVisitDate(c echo.Context, as *model.ASReceipt) bool {
	if as != nil && canActForGroupWork(c, as.WorkGroupID) {
		return true
	}
	if canActForOthers(c) {
		return true
	}
	if as == nil {
		return false
	}
	uid := currentUserID(c)
	if as.AssignedUserID != "" && as.AssignedUserID == uid {
		return true
	}
	name := ctxString(c, "user_name")
	username := ctxString(c, "username")
	if as.AssignedTo != "" {
		if as.AssignedTo == name || as.AssignedTo == username {
			return true
		}
	}
	return false
}

func normalizeVisitDate(s string) string {
	return model.NormalizeAppDate(s)
}

func viewAsActive(c echo.Context) bool {
	return strings.TrimSpace(ctxString(c, "view_as_user_id")) != ""
}

func canReceiveAS(c echo.Context) bool {
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	return hasPerm(c, model.PermASCreate)
}

func canProcessAS(c echo.Context) bool {
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	return hasPerm(c, model.PermASProcess)
}

func canEditASContent(c echo.Context, createdByUserID string) bool {
	if isReadOnly(c) {
		return false
	}
	a := model.PermAccess(currentRole(c), model.PermASEdit)
	if currentRole(c) == model.RoleVisionAdmin || (currentRole(c) == model.RoleOrgAdmin && orgAdminInHome(c)) {
		a = model.AccessFull
	}
	if a == model.AccessFull {
		return true
	}
	if a != model.AccessOwn {
		return false
	}
	uid := strings.TrimSpace(identityUserID(c))
	cb := strings.TrimSpace(createdByUserID)
	if cb == "" || uid == "" {
		return true
	}
	return cb == uid
}

// isASOwner D-65. 등록자 또는 배정 담당자. 읽기 전용·시점 보기는 본인으로 보지 않는다.
func isASOwner(c echo.Context, as *model.ASReceipt) bool {
	if as == nil || isReadOnly(c) || viewAsActive(c) {
		return false
	}
	uid := strings.TrimSpace(identityUserID(c))
	if uid != "" && uid == strings.TrimSpace(as.CreatedByUserID) {
		return true
	}
	return assigneeIsMine(c, as.AssignedTo, as.AssignedUserID)
}

func canEditASReceipt(c echo.Context, as *model.ASReceipt) bool {
	if as == nil || isReadOnly(c) || viewAsActive(c) {
		return false
	}
	if isASOwner(c, as) {
		return true
	}
	return canActForGroupWork(c, as.WorkGroupID)
}

func canSaveASReceipt(c echo.Context, as *model.ASReceipt, canMod bool) bool {
	if !canEditASReceipt(c, as) {
		return false
	}
	if isASClosedStatus(as.Status) {
		return canMod
	}
	return true
}

func asUnlockAllowsClosed(c echo.Context, as *model.ASReceipt, unlockOK bool) bool {
	if as == nil {
		return false
	}
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	if !isASClosedStatus(as.Status) {
		return true
	}
	if isASOwner(c, as) {
		return true
	}
	if canActForGroupWork(c, as.WorkGroupID) {
		if currentRole(c) == model.RoleVisionAdmin {
			return unlockOK
		}
		return true
	}
	if isAdminRole(c) {
		return unlockOK
	}
	return false
}

// isASClosedStatus 완료·종료 — 기본 읽기 전용
func isASClosedStatus(status string) bool {
	return model.CanReopenAS(status)
}

func canViewMaster(c echo.Context) bool {
	return hasPerm(c, model.PermMasterView)
}

// contactViewAllowed 담당자 관리·이력 조회 가능 여부. 메뉴(nav_menu.go)와 라우트가 같은 함수를 쓴다. 95-260
func contactViewAllowed(role string, perms []string) bool {
	return model.ContactPermGranted(role, perms, model.PermContactView,
		model.PermMasterView, model.PermMasterEdit, model.PermMasterWrite)
}

func canViewContacts(c echo.Context) bool {
	return contactViewAllowed(currentRole(c), currentPerms(c))
}

func canCreateContacts(c echo.Context) bool {
	return !isReadOnly(c) && model.ContactPermGranted(currentRole(c), currentPerms(c), model.PermContactCreate,
		model.PermMasterCreate, model.PermMasterEdit, model.PermMasterWrite)
}

func canEditContacts(c echo.Context) bool {
	return !isReadOnly(c) && model.ContactPermGranted(currentRole(c), currentPerms(c), model.PermContactEdit,
		model.PermMasterEdit, model.PermMasterWrite)
}

// RequireContactView 담당자 관리·이력·상세·검색 API. adminOnly(코드 수정 권한)를 대신한다. 95-260
func (h *AuthHandler) RequireContactView(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canViewContacts(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireContactCreate(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canCreateContacts(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireContactEdit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canEditContacts(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func canWriteMaster(c echo.Context) bool {
	if isReadOnly(c) {
		return false
	}
	return hasPerm(c, model.PermMasterWrite) || hasPerm(c, model.PermMasterEdit)
}

func canDeactivateCustomer(c echo.Context) bool {
	if isReadOnly(c) || !model.IsInternalStaffRole(currentRole(c)) {
		return false
	}
	return isAdminRole(c)
}

func requireInternalStaff(c echo.Context) error {
	if !model.IsInternalStaffRole(currentRole(c)) {
		return echo.ErrForbidden
	}
	return nil
}

func canManageCodes(c echo.Context) bool {
	return hasPerm(c, model.PermCodesUsers)
}

func canViewAnalysis(c echo.Context) bool {
	return hasPerm(c, model.PermAnalysis)
}

func canViewMaintenance(c echo.Context) bool {
	return hasPerm(c, model.PermMaintenance) || hasPerm(c, model.PermMaintenanceEdit)
}

// canEditMaintenanceSchedule 정기점검 방문 일정 수정
func canEditMaintenanceSchedule(c echo.Context) bool {
	if isReadOnly(c) || viewAsActive(c) {
		return false
	}
	return hasPerm(c, model.PermMaintenanceEdit)
}

// mntScopeAll 정기점검 일정 조회 범위 — 관리자는 항상 전체, 기술담당은 all=1 일 때만 전체
func mntScopeAll(c echo.Context) bool {
	if isAdminRole(c) {
		return true
	}
	if !isTechRole(c) {
		return true
	}
	v := c.QueryParam("all")
	if v == "" {
		v = c.FormValue("all")
	}
	return v == "1"
}

func (h *AuthHandler) RequireMaintenanceEdit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canEditMaintenanceSchedule(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func assigneeKeys(c echo.Context) []string {
	return []string{ctxString(c, "user_name"), ctxString(c, "username")}
}

// assigneeIsMine 현재 사용자 이름·아이디가 담당자와 같으면 true. assigneeKeys 를 쓴다.
func assigneeIsMine(c echo.Context, assignee, assignedUserID string) bool {
	uid := strings.TrimSpace(identityUserID(c))
	if uid != "" && strings.TrimSpace(assignedUserID) == uid {
		return true
	}
	name := strings.TrimSpace(assignee)
	if name == "" {
		return false
	}
	for _, k := range identityKeys(c) {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(k) == name {
			return true
		}
	}
	return false
}

// canEditTask §37.3 — 보는 것과 고치는 것을 나눈다.
// canWriteWorkboard 로 쓰기 권한을 열고, 기술·영업은 assigneeKeys 로 내 배정만 허용한다.
func canEditTask(c echo.Context, assignee, assignedUserID string, groupID ...string) bool {
	if isReadOnly(c) {
		return false
	}
	gid := ""
	if len(groupID) > 0 {
		gid = groupID[0]
	}
	if canActForGroupWork(c, gid) {
		return true
	}
	if isAdminRole(c) || isOfficeRole(c) {
		return true
	}
	if isTechRole(c) {
		if !canWriteWorkboard(c) {
			return false
		}
		return assigneeIsMine(c, assignee, assignedUserID)
	}
	if isSalesRole(c) {
		return assigneeIsMine(c, assignee, assignedUserID)
	}
	return false
}

func denyUnlessCanEditTask(c echo.Context, t *model.WorkTask) error {
	if t == nil {
		return echo.ErrNotFound
	}
	if !canEditTask(c, t.Assignee, t.AssigneeUserID, t.WorkGroupID) && !collabAllows(c, t) {
		return echo.ErrForbidden
	}
	return nil
}

func currentUserDisplayName(c echo.Context) string {
	n := strings.TrimSpace(ctxString(c, "user_name"))
	if n != "" {
		return n
	}
	return strings.TrimSpace(ctxString(c, "username"))
}

func currentUserID(c echo.Context) string {
	return ctxString(c, "user_id")
}

// RequireActiveRole 옵저버는 전체 화면 조회(GET) 가능, 쓰기는 계정만 허용
func (h *AuthHandler) RequireActiveRole(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !isSuspendedRole(c) {
			return next(c)
		}
		path := c.Request().URL.Path
		method := c.Request().Method
		if method == http.MethodGet || method == http.MethodHead {
			return next(c)
		}
		// 계정 프로필·비밀번호 변경만 POST 허용
		if strings.HasPrefix(path, "/account/") || strings.HasPrefix(path, "/view-as") {
			return next(c)
		}
		return c.Redirect(http.StatusSeeOther, path)
	}
}

func (h *AuthHandler) RequireAdminMW(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if currentRole(c) == model.RoleCLevel {
			return h.forbidden(c)
		}
		if isAdminRole(c) || hasPerm(c, model.PermCodesUsers) {
			return next(c)
		}
		// 옵저버: 관리 메뉴도 조회(GET)만
		if isReadOnly(c) && (c.Request().Method == http.MethodGet || c.Request().Method == http.MethodHead) {
			return next(c)
		}
		return h.forbidden(c)
	}
}

// RequireAdminOnly 관리자 등급만. 시스템 정보처럼 커밋 해시를 보여 주는 화면에 쓴다. §40.5.2
func (h *AuthHandler) RequireAdminOnly(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !isAdminRole(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireReceiveAS(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canReceiveAS(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireProcessAS(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canProcessAS(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireMasterView(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canViewMaster(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

func (h *AuthHandler) RequireMasterWrite(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if !canWriteMaster(c) {
			return h.forbidden(c)
		}
		return next(c)
	}
}

// parsePermForm 체크박스 name=perm 수집
func parsePermForm(c echo.Context) string {
	form, err := c.FormParams()
	if err != nil || form == nil {
		return ""
	}
	return model.FormatPermissions(form["perm"])
}
