package model

import (
	"strconv"
	"strings"
	"time"
)

const (
	WBTaskWaiting    = "waiting"
	WBTaskInProgress = "in_progress"
	WBTaskReview     = "review"   // 검토중 — 칸반「진행중」열 뱃지 (§33.5.2)
	WBTaskHold       = "hold"     // 보류 → 진행중 열 뱃지
	WBTaskTransfer   = "transfer" // 이관 → 진행중 열 뱃지
	WBTaskComplete   = "complete"
	// inbox / waiting_for / cancelled 는 work_gtd.go
)

const (
	WBPriorityUrgent = "urgent"
	WBPriorityHigh   = "high"
	WBPriorityNormal = "normal"
	WBPriorityLow    = "low"
)

const (
	WBProjectActive   = "active"
	WBProjectComplete = "complete"
	WBProjectArchived = "archived"
)

// 업무 구분: 행정/지원·영업은 직접 등록, AS·정기점검은 원본 배치 시 자동 등록
const (
	WBWorkAdmin       = "admin"
	WBWorkSupport     = "support"
	WBWorkAS          = "as"
	WBWorkMaintenance = "maintenance"
	WBWorkSales       = "sales"        // 영업활동
	WBWorkProjectWork = "project_work" // 구축·공사 작업
)

const (
	WBWorkSubtypeBuild        = "build"
	WBWorkSubtypeConstruction = "construction"
	WBWorkSubtypeOther        = "other"
)

// work_tasks.source_role. 같은 활동이 「한 일」과 「다음 할 일」 두 업무를 만들 때 가른다. §45
const (
	WBSourceRoleDone = "done"
	WBSourceRoleNext = "next"
)

// 업무 등록 일정표에 올리는 카드의 출처. 빈 값은 행정관련 업무(직접 등록).
const (
	WBSourceAS            = "as"
	WBSourceASWork        = "as_work"
	WBSourceMaintenance   = "maintenance"
	WBSourceSalesActivity = "sales_activity"
	WBSourceSales         = "sales"
	// WBSourceWorkGroup 95-262 #3: 그룹 업무의 구성원별 업무(source_id=원 업무, source_role=member:<user_id>).
	WBSourceWorkGroup = "work_group"
)

// work_tasks.assignee_source. AS 동기화는 'as' 만 덮어쓰고, 일일 업무에서 직접 바꾼 'manual' 은 유지한다. §42.3
const (
	WBAssigneeSourceAS     = "as"
	WBAssigneeSourceManual = "manual"
)

// work_task_members.member_role (§7.7.2). work_tasks.assignee 는 주담당(owner)과 같다.
const (
	WBMemberOwner   = "owner"
	WBMemberSupport = "support"
)

// WBCategory 일정표 카드의 분류: as / maintenance / sales_activity / admin
// source_type 뿐 아니라 접두어 "sales" 도 영업으로 둔다. 기본값(admin)으로 떨어지면 「행정」으로 보인다.
func WBCategory(sourceType string) string {
	switch sourceType {
	case WBSourceAS:
		return WBSourceAS
	case WBSourceMaintenance:
		return WBSourceMaintenance
	case WBSourceSalesActivity, WBSourceSales:
		return WBSourceSalesActivity
	case WBWorkProjectWork:
		return WBWorkProjectWork
	default:
		return WBWorkAdmin
	}
}

func WBCategoryLabel(cat string) string {
	switch cat {
	case WBSourceAS:
		return "AS"
	case WBSourceMaintenance:
		return "점검"
	case WBSourceSalesActivity, WBSourceSales:
		return "영업"
	case WBWorkProjectWork:
		return "작업"
	default:
		return "행정"
	}
}

func WBCategoryClass(cat string) string {
	switch cat {
	case WBSourceAS:
		return "bg-rose-100 text-rose-800 border border-rose-300 border-l-[3px] border-l-rose-500 shadow-sm"
	case WBSourceMaintenance:
		return "bg-sky-100 text-sky-800 border border-sky-300 border-l-[3px] border-l-sky-500 shadow-sm"
	case WBSourceSalesActivity, WorkPrefixSales:
		return "bg-orange-100 text-orange-800 border border-orange-300 border-l-[3px] border-l-orange-500 shadow-sm"
	case WBWorkProjectWork:
		return "bg-emerald-100 text-emerald-800 border border-emerald-300 border-l-[3px] border-l-emerald-600 shadow-sm"
	default:
		return "bg-violet-100 text-violet-800 border border-violet-300 border-l-[3px] border-l-violet-500 shadow-sm"
	}
}

// WBCard 업무 등록 화면의 카드 (일정표에 배치할 대상 · 배치된 업무 공통)
type WBCard struct {
	// AssigneeReassign 95-215: 미완료 업무의 담당이 그 조직 소속이 아니라 이름을 감췄다(「담당 재배정 필요」). 저장값은 그대로.
	AssigneeReassign bool
	// NoEdit 95-191: 완료·취소 업무를 고칠 수 없는 사용자에게는 「수정」 주소를 주지 않는다.
	NoEdit              bool
	Kind                string `json:"kind"`          // as | maintenance | task
	RefID               string `json:"ref_id"`        // as_id / visit_id / task_id
	Category            string `json:"category"`      // as | maintenance | sales_activity | admin
	Title               string `json:"title"`         // 카드 본문 ([AS]고객명 · [영업]제목 등)
	SubTitle            string `json:"sub_title"`     // 증상·설명
	ProductType         string `json:"product_type"`  // 정기점검 점검 대상(색 구분용)
	SourceNumber        string `json:"source_number"` // AS 접수번호 / 정기점검 방문번호
	SourceHref          string `json:"source_href"`   // 원본 화면 링크(연간 일정 등)
	ActionHref          string `json:"action_href"`   // 조치 화면(있으면 DetailHref 우선)
	Assignee            string `json:"assignee"`
	WorkDate            string `json:"work_date"`
	StartTime           string `json:"start_time"`
	EndTime             string `json:"end_time"`
	DurationMin         int    `json:"duration_min"`
	PlannedDay          string `json:"planned_day"`
	TaskID              string `json:"task_id"`
	SourceRole          string `json:"source_role,omitempty"`
	ParentTaskID        string `json:"parent_task_id,omitempty"`
	Status              string `json:"status,omitempty"`       // 업무처리현황 등 표시용
	StatusLabel         string `json:"status_label,omitempty"` // 완료·부분완료 등
	ProjectID           string `json:"project_id,omitempty"`
	WorkGroupName       string `json:"work_group_name,omitempty"`
	ProjectMatchPending bool   `json:"project_match_pending,omitempty"`
	Unassigned          bool   `json:"unassigned,omitempty"`
	Dimmed              bool   `json:"dimmed,omitempty"`
	Tentative           bool   `json:"tentative,omitempty"` // 하위업무 가배정. 집계에는 안 씀
	// 95-262 #6: 여러 날 업무의 일자별 부분 완료. 「부분완료 n/N일」 칩. 업무 전체 상태는 바꾸지 않는다.
	PartialDays  int    `json:"partial_days,omitempty"`
	PartialLabel string `json:"partial_label,omitempty"`
}

// Label 카드 앞에 붙는 분류 표시: [AS] / [점검] / [영업] / [행정]
func (c WBCard) Label() string { return "[" + WBCategoryLabel(c.Category) + "]" }

// DetailHref 「조치」— AS는 `/as/{id}/action`, 정기점검은 방문 조치(`/maintenance/visits/{id}/action`).
// 수정(EditHref)과 분리. 미배치 팔레트는 빈 문자열 → 「등록」모달.
func (c WBCard) DetailHref() string {
	placed := c.TaskID != "" || (c.Kind == "task" && c.RefID != "")
	if !placed {
		return ""
	}
	if href := strings.TrimSpace(c.ActionHref); href != "" {
		return href
	}
	if c.Category == WBWorkProjectWork {
		if id := c.taskID(); id != "" {
			return "/workboard/tasks/" + id + "/action"
		}
	}
	if c.Category == WBSourceAS {
		src := strings.TrimSpace(c.SourceHref)
		if strings.HasSuffix(src, "/action") {
			return src
		}
		asID := strings.TrimPrefix(src, "/as/")
		if asID != "" && !strings.Contains(asID, "/") {
			return ASOpenHref(asID)
		}
	}
	if c.Category == WBSourceMaintenance {
		// Kind=maintenance 팔레트 RefID=visit_id (배치된 task는 ActionHref 사용)
		if c.Kind == WBSourceMaintenance && strings.TrimSpace(c.RefID) != "" {
			return "/maintenance/visits/" + c.RefID + "/action"
		}
	}
	if id := c.taskID(); id != "" {
		return "/workboard/tasks/" + id
	}
	return ""
}

func (c WBCard) taskID() string {
	if c.TaskID != "" {
		return c.TaskID
	}
	if c.Kind == "task" && c.RefID != "" {
		return c.RefID
	}
	return ""
}

// EditHref 「수정」— 일일 업무 등록 메뉴의 수정 화면(`/workboard/tasks/{id}/edit`).
func (c WBCard) EditHref() string {
	if c.NoEdit {
		return ""
	}
	if id := c.taskID(); id != "" {
		return "/workboard/tasks/" + id + "/edit"
	}
	return ""
}

func WBWorkTypeLabel(s string) string {
	switch s {
	case WBWorkAdmin:
		return "행정업무"
	case WBWorkSupport:
		return "지원업무"
	case WBWorkAS: // = WBSourceAS
		return "AS"
	case WBWorkMaintenance: // = WBSourceMaintenance
		return "정기점검"
	case WBWorkSales:
		return "영업활동"
	case WBWorkProjectWork:
		return "작업"
	default:
		return s
	}
}

func WBWorkTypeClass(s string) string {
	switch s {
	case WBWorkAdmin:
		return "bg-violet-100 text-violet-700"
	case WBWorkSupport:
		return "bg-teal-100 text-teal-700"
	case WBWorkAS:
		return "bg-rose-100 text-rose-700"
	case WBWorkMaintenance:
		return "bg-sky-100 text-sky-700"
	case WBWorkSales:
		return "bg-orange-100 text-orange-700"
	case WBWorkProjectWork:
		return "bg-emerald-100 text-emerald-800"
	default:
		return "bg-gray-100 text-gray-600"
	}
}

const (
	WorkResultDone     = "done"
	WorkResultPartial  = "partial"
	WorkResultHold     = "hold"
	WorkResultTransfer = "transfer"
	WorkResultCancel   = "cancel"
	WorkSourcePartial  = "partial"
)

func WorkTaskActionStatusLabel(status, resultCode string) string {
	switch strings.TrimSpace(resultCode) {
	case WorkResultDone:
		return "완료"
	case WorkResultPartial:
		return "일부완료"
	case WorkResultHold:
		return "보류"
	case WorkResultTransfer:
		return "이관"
	case WorkResultCancel:
		return "취소"
	case "resume":
		return "재개"
	}
	if strings.TrimSpace(status) == StatusPartialComplete {
		return "일부완료"
	}
	return WBTaskStatusLabel(status)
}

func WBTaskStatusLabel(s string) string {
	switch s {
	case WBTaskWaiting:
		return "오늘예정업무"
	case WBTaskInProgress:
		return "진행중"
	case WBTaskHold:
		return "보류"
	case WBTaskTransfer:
		return "이관"
	case WBTaskReview:
		return "검토"
	case WBTaskInbox:
		return "수집함"
	case WBTaskWaitingFor:
		return "회신 대기"
	case WBTaskCancelled:
		return "취소"
	case WBTaskComplete:
		return "완료"
	case StatusPartialComplete:
		return "부분완료"
	case "done", "visit_done":
		return "완료"
	default:
		return s
	}
}

// ASStatusDisplayLabel AS 원본 상태 → 업무처리현황 카드 표기
func ASStatusDisplayLabel(asStatus string) string {
	switch strings.TrimSpace(asStatus) {
	case "completed", "closed":
		return "완료"
	case StatusPartialComplete:
		return "부분완료"
	case "hold":
		return "보류"
	case "transfer":
		return "이관"
	case "in_progress":
		return "진행중"
	case "assigned":
		return "담당자 배정"
	case "received":
		return "접수"
	case "cancelled":
		return "접수취소"
	default:
		return asStatus
	}
}

// WBKanbanBucket 칸반 열 키. §33.5.2 3열 — 할 일 / 진행중 / 완료.
// 보류·이관·회신 대기·검토중은 진행중. 취소는 칸반에 올리지 않는다.
func WBKanbanBucket(status string) string {
	switch status {
	case WBTaskCancelled:
		return ""
	case WBTaskInProgress, WBTaskHold, WBTaskTransfer, WBTaskReview, WBTaskWaitingFor:
		return WBTaskInProgress
	case WBTaskComplete:
		return WBTaskComplete
	default:
		return WBTaskWaiting
	}
}

// WBKanbanBadge 진행중 열에서 보류·이관·회신대기를 구분하는 뱃지 문구. §33.5.2
func WBKanbanBadge(status string) string {
	switch strings.TrimSpace(status) {
	case WBTaskHold:
		return "보류"
	case WBTaskTransfer:
		return "이관"
	case WBTaskWaitingFor:
		return "회신대기"
	case WBTaskReview:
		return "검토중"
	default:
		return ""
	}
}

func WBKanbanBadgeClass(status string) string {
	switch strings.TrimSpace(status) {
	case WBTaskHold:
		return "bg-amber-100 text-amber-900"
	case WBTaskTransfer:
		return "bg-sky-100 text-sky-800"
	case WBTaskWaitingFor:
		return "bg-indigo-100 text-indigo-800"
	case WBTaskReview:
		return "bg-orange-100 text-orange-800"
	default:
		return ""
	}
}

// MapASStatusToWB 원본 상태 → 통합 칸반용 work_tasks 상태. §33.5.2 · §33.9.1
// AS·정기점검·행정/지원을 한 함수로 맞춘다. 보류·이관·회신대기·검토중은 뱃지용으로 남기고,
// WBKanbanBucket이 진행중 열로 보낸다. 취소는 빈 문자열(칸반 제외).
func MapASStatusToWB(asStatus string) string {
	switch strings.TrimSpace(asStatus) {
	case WBTaskCancelled:
		return ""
	case WBTaskHold:
		return WBTaskHold
	case WBTaskTransfer:
		return WBTaskTransfer
	case WBTaskWaitingFor:
		return WBTaskWaitingFor
	case WBTaskReview:
		return WBTaskReview
	case "completed", "closed", WBTaskComplete, "done", StatusAdminWork:
		return WBTaskComplete
	case "received", WBTaskWaiting, WBTaskInbox, "planned", "open":
		return WBTaskWaiting
	case StatusPartialComplete, WBTaskInProgress, "assigned":
		return WBTaskInProgress
	default:
		return WBTaskInProgress
	}
}

// WBTaskOnDate 배정일(없으면 예정일)이 date(YYYY-MM-DD)와 같은지.
func WBTaskOnDate(t WorkTask, date string) bool {
	d := strings.TrimSpace(t.WorkDate)
	if d == "" {
		d = strings.TrimSpace(t.DueDate)
	}
	return d != "" && d == date
}

func WBPriorityLabel(s string) string {
	switch s {
	case WBPriorityUrgent:
		return "긴급"
	case WBPriorityHigh:
		return "높음"
	case WBPriorityNormal:
		return "보통"
	case WBPriorityLow:
		return "낮음"
	default:
		return s
	}
}

func WBProjectStatusLabel(s string) string {
	switch s {
	case WBProjectActive:
		return "진행"
	case WBProjectComplete:
		return "완료"
	case WBProjectArchived:
		return "보관"
	default:
		return s
	}
}

type WorkProject struct {
	ProjectID         string    `json:"project_id"`
	Name              string    `json:"name"`       // 사업명
	ShortName         string    `json:"short_name"` // 목록용 짧은 이름
	PlanYear          int       `json:"plan_year"`  // 사업 연도
	IsPaid            bool      `json:"is_paid"`    // 유상(true)/무상(false)
	SortOrder         int       `json:"sort_order"`
	OrderingPartyID   string    `json:"ordering_party_id"` // 발주처(고객 마스터 연동)
	OrderingParty     string    `json:"ordering_party"`    // 발주처 직접입력
	CustomerID        string    `json:"customer_id"`       // 고객
	ContractType      string    `json:"contract_type"`     // 계약방식
	BillingType       string    `json:"billing_type"`      // 청구방식
	StartDate         string    `json:"start_date"`        // 계약기간 시작
	EndDate           string    `json:"end_date"`          // 계약기간 마감
	Notes             string    `json:"notes"`             // 비고
	ContactID         string    `json:"contact_id"`        // 고객 담당자
	Color             string    `json:"color"`
	Status            string    `json:"status"`
	SalesProjectID    string    `json:"sales_project_id,omitempty"`
	SalesNo           string    `json:"sales_no,omitempty"`
	SalesStage        string    `json:"sales_stage,omitempty"`
	SalesCloseReason  string    `json:"sales_close_reason,omitempty"`
	ContractAmount    int       `json:"contract_amount,omitempty"`
	ContractNo        string    `json:"contract_no,omitempty"`
	ContractDate      string    `json:"contract_date,omitempty"`
	ContractCategory  string    `json:"contract_category,omitempty"`
	AmountVATKnown    bool      `json:"amount_vat_known,omitempty"`
	AmountVATIncluded bool      `json:"amount_vat_included,omitempty"`
	ProjectKind       string    `json:"project_kind,omitempty"`
	ProjectKindSet    int       `json:"project_kind_set,omitempty"`
	SalesBizType      string    `json:"sales_biz_type,omitempty"`
	Direction         string    `json:"direction,omitempty"`
	OrgID             string    `json:"org_id,omitempty"`
	OrgLabel          string    `json:"org_label,omitempty"`
	IsShared          bool      `json:"is_shared,omitempty"`
	ShareFrom         string    `json:"share_from,omitempty"`
	ShareTo           string    `json:"share_to,omitempty"`
	RelatedOrgIDs     []string  `json:"related_org_ids,omitempty"`
	RelatedOrgs       []Org     `json:"related_orgs,omitempty"`
	RelatedLine       string    `json:"related_line,omitempty"`
	Related           bool      `json:"related,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`

	CustomerName      string `json:"customer_name,omitempty"`
	ContactName       string `json:"contact_name,omitempty"`
	OrderingPartyName string `json:"ordering_party_name,omitempty"`

	// 상세·목록 보조
	ScopeRules  []ProjectScopeRule `json:"scope_rules,omitempty"`
	ASCount     int                `json:"as_count,omitempty"`
	MntCount    int                `json:"mnt_count,omitempty"`
	TaskCount   int                `json:"task_count,omitempty"`
	AssetCount  int                `json:"asset_count,omitempty"`
	OrderAmount int                `json:"order_amount,omitempty"` // 연결된 수주 합계. §49.9
}

func (p WorkProject) OrderContractLabel() string {
	return AmountPairLabel(p.OrderAmount, p.ContractAmount)
}

// DuplicateProjectNameGroup 같은 이름·같은 고객의 사업이 둘 이상. §68.8
type DuplicateProjectNameGroup struct {
	Name         string
	CustomerID   string
	CustomerName string
	Count        int
	IDs          []string
}

func DuplicateProjectNameGroups(items []WorkProject) []DuplicateProjectNameGroup {
	type bag struct {
		g DuplicateProjectNameGroup
	}
	order := []string{}
	m := map[string]*bag{}
	for _, p := range items {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		key := name + "\x00" + strings.TrimSpace(p.CustomerID)
		b, ok := m[key]
		if !ok {
			b = &bag{g: DuplicateProjectNameGroup{
				Name: name, CustomerID: p.CustomerID, CustomerName: p.CustomerName,
			}}
			m[key] = b
			order = append(order, key)
		}
		b.g.Count++
		b.g.IDs = append(b.g.IDs, p.ProjectID)
		if b.g.CustomerName == "" {
			b.g.CustomerName = p.CustomerName
		}
	}
	var out []DuplicateProjectNameGroup
	for _, key := range order {
		g := m[key].g
		if g.Count < 2 {
			continue
		}
		out = append(out, g)
	}
	return out
}

// 범위 규칙 제품키 · 업무유형
const (
	ProductKeyKLAS       = "klas"
	ProductKeySejongKLAS = "sejong_klas"
	ProductKeyAnrobotics = "anrobotics"

	ScopeWorkAS          = "as"
	ScopeWorkMaintenance = "maintenance"
	ScopeWorkAdmin       = "admin"
)

// ProjectScopeRule 사업 귀속 규칙(상위기관 × 제품 × 업무유형)
type ProjectScopeRule struct {
	RuleID           string `json:"rule_id"`
	ProjectID        string `json:"project_id"`
	ParentCustomerID string `json:"parent_customer_id"`
	ProductKeys      string `json:"product_keys"` // klas,sejong_klas,anrobotics
	WorkKinds        string `json:"work_kinds"`   // as,maintenance,admin
	Notes            string `json:"notes"`

	ParentOrgName string `json:"parent_org_name,omitempty"`
}

// UnresolvedProjectRow 사업 귀속 해석 실패 건 (§16.6.9). 조용히 버리지 않고 관리 화면에 모은다.
type UnresolvedProjectRow struct {
	Kind        string // as | maintenance
	KindLabel   string
	ID          string
	Number      string
	Date        string
	CustomerID  string
	OrgName     string
	ProductType string
	Reason      string
	Href        string
}

func (r ProjectScopeRule) HasWorkKind(kind string) bool {
	kind = strings.TrimSpace(kind)
	for _, p := range strings.Split(r.WorkKinds, ",") {
		if strings.TrimSpace(p) == kind {
			return true
		}
	}
	return false
}

func (r ProjectScopeRule) ProductKeySlice() []string {
	var out []string
	for _, p := range strings.Split(r.ProductKeys, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func ProductKeyLabel(k string) string {
	switch strings.TrimSpace(k) {
	case ProductKeyKLAS:
		return "KLAS"
	case ProductKeySejongKLAS:
		return "세종 KLAS"
	case ProductKeyAnrobotics:
		return "앤로보틱스"
	default:
		return k
	}
}

func ScopeWorkKindLabel(k string) string {
	switch strings.TrimSpace(k) {
	case ScopeWorkAS:
		return "AS"
	case ScopeWorkMaintenance:
		return "정기점검"
	case ScopeWorkAdmin:
		return "행정/지원"
	default:
		return k
	}
}

func ProductKeysLabel(csv string) string {
	var parts []string
	for _, k := range strings.Split(csv, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		parts = append(parts, ProductKeyLabel(k))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func ScopeWorkKindsLabel(csv string) string {
	var parts []string
	for _, k := range strings.Split(csv, ",") {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		parts = append(parts, ScopeWorkKindLabel(k))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func (p WorkProject) PaidLabel() string {
	if p.IsPaid {
		return "유상"
	}
	return "무상"
}

func (p WorkProject) DisplayName() string {
	if strings.TrimSpace(p.ShortName) != "" {
		return p.ShortName
	}
	return p.Name
}

// ProjectMatchRow 사업 상세에 보이는 매칭 건 요약
type ProjectMatchRow struct {
	ID          string `json:"id"`
	Number      string `json:"number"`
	Date        string `json:"date"`
	OrgName     string `json:"org_name"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Href        string `json:"href"`
	ProductHint string `json:"product_hint"`
}

// OrderingPartyLabel 발주처 표시명 (고객 마스터 연동 우선, 없으면 직접입력값)
func (p WorkProject) OrderingPartyLabel() string {
	if p.OrderingPartyName != "" {
		return p.OrderingPartyName
	}
	return p.OrderingParty
}

func (p WorkProject) ContractNoLabel() string {
	if s := strings.TrimSpace(p.ContractNo); s != "" {
		return s
	}
	return p.ProjectID
}

func (p WorkProject) CustomerOrParty() string {
	if s := strings.TrimSpace(p.CustomerName); s != "" {
		return s
	}
	return p.OrderingPartyLabel()
}

// ContractLifeStatus 저장하지 않는다. 만료·만료임박(30일)·유효. §46.10
func (p WorkProject) ContractLifeStatus(today string) string {
	end := strings.TrimSpace(p.EndDate)
	today = strings.TrimSpace(today)
	if today == "" {
		today = time.Now().Format("2006-01-02")
	}
	if end == "" {
		return "유효"
	}
	if end < today {
		return "만료"
	}
	due, err1 := time.ParseInLocation("2006-01-02", end, time.Local)
	now, err2 := time.ParseInLocation("2006-01-02", today, time.Local)
	if err1 != nil || err2 != nil {
		return "유효"
	}
	if !due.After(now.AddDate(0, 0, 30)) {
		return "만료임박"
	}
	return "유효"
}

func ContractKPI(items []WorkProject, today string) (totalN, validN, soonN int, totalAmt int64, avgDays string) {
	totalN = len(items)
	var daySum, dayN int
	for i := range items {
		st := items[i].ContractLifeStatus(today)
		if st == "유효" || st == "만료임박" {
			validN++
		}
		if st == "만료임박" {
			soonN++
		}
		totalAmt += int64(items[i].ContractAmount)
		s, e := strings.TrimSpace(items[i].StartDate), strings.TrimSpace(items[i].EndDate)
		stt, err1 := time.ParseInLocation("2006-01-02", s, time.Local)
		en, err2 := time.ParseInLocation("2006-01-02", e, time.Local)
		if err1 == nil && err2 == nil && !en.Before(stt) {
			daySum += int(en.Sub(stt).Hours()/24) + 1
			dayN++
		}
	}
	if dayN == 0 {
		avgDays = "—"
	} else {
		avgDays = strconv.Itoa(daySum/dayN) + "일"
	}
	return
}

type WorkTask struct {
	AssigneeReassign    bool      `json:"-"` // 95-215: 화면 표시용(저장 안 함). 미완료 업무의 담당이 조직 밖이라 이름을 감췄다.
	TaskID              string    `json:"task_id"`
	WorkType            string    `json:"work_type"`              // admin / support / as / maintenance / sales / project_work
	WorkSubtype         string    `json:"work_subtype,omitempty"` // build|construction|other
	ProjectID           string    `json:"project_id"`
	ProjectMatchPending bool      `json:"project_match_pending,omitempty"`
	Title               string    `json:"title"`
	Description         string    `json:"description"`
	DueDate             string    `json:"due_date"`
	WorkDate            string    `json:"work_date"`  // 수행일 YYYY-MM-DD
	StartTime           string    `json:"start_time"` // HH:MM (15분 단위)
	EndTime             string    `json:"end_time"`   // HH:MM
	DurationMin         int       `json:"duration_min"`
	Status              string    `json:"status"`
	Priority            string    `json:"priority"`
	Assignee            string    `json:"assignee"`
	AssigneeUserID      string    `json:"assignee_user_id,omitempty"`
	AssigneeSource      string    `json:"assignee_source,omitempty"` // as | manual. §42.3
	Tags                string    `json:"tags"`
	Progress            int       `json:"progress"`
	SourceType          string    `json:"source_type"`           // as / maintenance / sales_activity / 빈 값
	SourceID            string    `json:"source_id"`             // as_id / visit_id / activity_id
	SourceRole          string    `json:"source_role,omitempty"` // done | next
	ParentTaskID        string    `json:"parent_task_id"`
	CustomerID          string    `json:"customer_id"`   // 거래처(고객마스터)
	CustomerName        string    `json:"customer_name"` // 거래처 직접입력
	HoldReason          string    `json:"hold_reason"`
	ReviewDate          string    `json:"review_date"`
	CancelReason        string    `json:"cancel_reason"`
	WaitPartyKind       string    `json:"wait_party_kind"`
	WaitParty           string    `json:"wait_party"`
	WaitRequest         string    `json:"wait_request"`
	ReplyDueDate        string    `json:"reply_due_date"`
	NextCheckDate       string    `json:"next_check_date"`
	CompleteNote        string    `json:"complete_note"`
	WorkPlace           string    `json:"work_place,omitempty"` // office|field
	ActionTaken         string    `json:"action_taken,omitempty"`
	ResultCode          string    `json:"result_code,omitempty"` // done|partial|hold|transfer|cancel
	CompleteDatetime    string    `json:"complete_datetime,omitempty"`
	CustomerConfirmer   string    `json:"customer_confirmer,omitempty"`
	HoldNextAction      string    `json:"hold_next_action,omitempty"`
	TransferTo          string    `json:"transfer_to,omitempty"`
	TargetCategoryID    string    `json:"target_category_id,omitempty"`
	WorkReason          string    `json:"work_reason,omitempty"`
	ActionStartAt       string    `json:"action_start_at,omitempty"`
	ActionDurationMin   int       `json:"action_duration_min,omitempty"`
	ActionRemark        string    `json:"action_remark,omitempty"`
	RecurrencePossible  bool      `json:"recurrence_possible,omitempty"`
	CustomerConfirmedAt string    `json:"customer_confirmed_at,omitempty"`
	ReceiptDate         string    `json:"receipt_date"`  // 접수일 YYYY-MM-DD (§13.4)
	CompleteDate        string    `json:"complete_date"` // 완료일 YYYY-MM-DD. 완료 시 서버 기록
	RecurrenceRole      string    `json:"recurrence_role,omitempty"`
	OccurrenceSeq       int       `json:"occurrence_seq,omitempty"`
	OccurrenceStatus    string    `json:"occurrence_status,omitempty"`
	NotDoneReason       string    `json:"not_done_reason,omitempty"`
	BlockedReason       string    `json:"blocked_reason,omitempty"` // §42.7
	BlockedAt           string    `json:"blocked_at,omitempty"`
	OrgID               string    `json:"org_id,omitempty"`
	WorkGroupID         string    `json:"work_group_id,omitempty"`
	WorkGroupName       string    `json:"work_group_name,omitempty"`
	OrigWorkDate        string    `json:"orig_work_date,omitempty"`
	OrigDueDate         string    `json:"orig_due_date,omitempty"`
	CarryCount          int       `json:"carry_count,omitempty"`
	EstMinutes          int       `json:"est_minutes,omitempty"`
	NextActionDate      string    `json:"next_action_date,omitempty"`
	CompletionCondition string    `json:"completion_condition,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`

	ActivityLabel      string  `json:"activity_label,omitempty"` // 95-224 업무 구분 이름(목록 표시용)
	NeedCategory       bool    `json:"need_category,omitempty"`  // 95-224 사업도 구분도 없는 일반 업무 → 「분류 필요」
	ProjectName        string  `json:"project_name,omitempty"`
	ProjectColor       string  `json:"project_color,omitempty"`
	OrgName            string  `json:"org_name,omitempty"` // 거래처 표시명(기관명 또는 직접입력)
	SiteLine           string  `json:"site_line,omitempty"`
	DaysLeft           int     `json:"days_left"`
	ChildCount         int     `json:"child_count,omitempty"`
	Depth              int     `json:"depth,omitempty"`                // 목록 들여쓰기(1=상위)
	BoardHref          string  `json:"board_href,omitempty"`           // 칸반·목록 링크(원본 AS/점검 등)
	WaitingActionCount int     `json:"waiting_action_count,omitempty"` // 목록 뱃지: 회신 대기 n건
	LinkedAssets       []Asset `json:"linked_assets,omitempty"`        // work_task_assets. §48.4
}

// WorkTaskMember 업무 참여자 1명. work_task_members (§7.7.2).
// DurationMin 0 이면 업무 전체 소요시간을 따른다.
type WorkTaskMember struct {
	TaskID      string    `json:"task_id"`
	Assignee    string    `json:"assignee"`
	UserID      string    `json:"user_id,omitempty"`
	Role        string    `json:"member_role"`
	DurationMin int       `json:"duration_min"`
	SortOrder   int       `json:"sort_order"`
	CreatedAt   time.Time `json:"created_at"`
}

func (m WorkTaskMember) IsOwner() bool   { return m.Role == WBMemberOwner }
func (m WorkTaskMember) IsSupport() bool { return m.Role == WBMemberSupport }

// AssigneeIsManual 일일 업무에서 사람이 직접 바꾼 담당자. AS 동기화가 덮어쓰지 않는다. §42.3
// WorkTaskProcess 작업 조치 이력 1행 (95-11).
type WorkTaskProcess struct {
	ProcessID    string `json:"process_id"`
	TaskID       string `json:"task_id"`
	OrgID        string `json:"org_id"`
	ProcessAt    string `json:"process_at"`
	Worker       string `json:"worker"`
	WorkerUserID string `json:"worker_user_id"`
	WorkPlace    string `json:"work_place"`
	ResultCode   string `json:"result_code"`
	WorkContent  string `json:"work_content"`
	Note         string `json:"note"`
	NextDate     string `json:"next_date"`
	CreatedAt    string `json:"created_at"`
}

func (p WorkTaskProcess) ResultLabel() string {
	return WorkTaskActionStatusLabel("", p.ResultCode)
}

func (t WorkTask) AssigneeIsManual() bool {
	return strings.TrimSpace(t.AssigneeSource) == WBAssigneeSourceManual
}

// CustomerLabel 거래처 표시. 고객마스터 기관명 우선, 없으면 직접입력.
func (t WorkTask) CustomerLabel() string {
	if s := strings.TrimSpace(t.OrgName); s != "" {
		return s
	}
	return strings.TrimSpace(t.CustomerName)
}

// WorkTaskOpenHref 작업은 조치 화면, 그 외는 업무 상세.
func WorkTaskOpenHref(taskID, workType string) string {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return ""
	}
	if workType == WBWorkProjectWork {
		return "/workboard/tasks/" + id + "/action"
	}
	return "/workboard/tasks/" + id
}

// DetailHref 일일 업무 현황 카드/목록 링크
func (t WorkTask) DetailHref() string {
	if t.WorkType == WBWorkProjectWork && t.TaskID != "" && !strings.HasPrefix(t.TaskID, "ext:") {
		return "/workboard/tasks/" + t.TaskID + "/action"
	}
	if strings.TrimSpace(t.BoardHref) != "" {
		return t.BoardHref
	}
	if t.SourceType == WBSourceASWork && t.SourceID != "" {
		return "/as/work/" + t.SourceID + "/action"
	}
	if t.TaskID != "" && !strings.HasPrefix(t.TaskID, "ext:") {
		return "/workboard/tasks/" + t.TaskID
	}
	if t.SourceType == WBSourceAS && t.SourceID != "" {
		return ASOpenHref(t.SourceID)
	}
	if t.SourceType == WBSourceMaintenance && t.SourceID != "" {
		return "/maintenance/visits/" + t.SourceID
	}
	return "#"
}

// WBCardAsWaitingTask 오늘 예정 팔레트 카드 → 오늘예정업무 열용 업무
func WBCardAsWaitingTask(c WBCard) WorkTask {
	workType := WBWorkAdmin
	sourceType := ""
	switch c.Category {
	case WBSourceAS: // = WBWorkAS
		workType = WBWorkAS
		sourceType = WBSourceAS
	case WBSourceMaintenance: // = WBWorkMaintenance
		workType = WBWorkMaintenance
		sourceType = WBSourceMaintenance
	case WBWorkSupport:
		workType = WBWorkSupport
	case WBSourceSalesActivity:
		workType = WBWorkSales
		sourceType = WBSourceSalesActivity
	case WBWorkProjectWork:
		workType = WBWorkProjectWork
	}
	taskID := strings.TrimSpace(c.TaskID)
	if taskID == "" {
		taskID = "ext:" + c.Kind + ":" + c.RefID
	}
	href := strings.TrimSpace(c.ActionHref)
	if href == "" {
		href = strings.TrimSpace(c.SourceHref)
	}
	if href == "" && taskID != "" && !strings.HasPrefix(taskID, "ext:") {
		if workType == WBWorkProjectWork {
			href = "/workboard/tasks/" + taskID + "/action"
		} else {
			href = "/workboard/tasks/" + taskID
		}
	}
	return WorkTask{
		TaskID:      taskID,
		WorkType:    workType,
		Title:       c.Title,
		Description: c.SubTitle,
		DueDate:     c.PlannedDay,
		WorkDate:    c.PlannedDay,
		Status:      WBTaskWaiting,
		Priority:    WBPriorityNormal,
		Assignee:    c.Assignee,
		SourceType:  sourceType,
		SourceID:    c.RefID,
		BoardHref:   href,
		DaysLeft:    0,
	}
}

type WBSummary struct {
	TotalTasks   int
	AS           int // 오늘 예정 AS
	Maintenance  int // 오늘 예정 정기점검
	Admin        int // 오늘 예정 행정·사업지원
	Sales        int // 오늘 예정 영업활동
	ProjectWork  int // 오늘 예정 작업(구축·공사)
	Waiting      int // 상태별(하위호환)
	InProgress   int
	Review       int
	Complete     int
	Urgent       int
	ProjectCount int
}

// WBWorkTypeBucket 일일 업무 현황 열 키: as / maintenance / sales / admin(행정·지원)
func WBWorkTypeBucket(workType string) string {
	switch workType {
	case WBWorkAS:
		return WBWorkAS
	case WBWorkMaintenance:
		return WBWorkMaintenance
	case WBWorkSales:
		return WBWorkSales
	case WBWorkProjectWork:
		return WBWorkProjectWork
	default:
		return WBWorkAdmin // admin + support
	}
}

// NormalizeDirectWorkType 직접 등록 업무 구분. AS·점검은 원본에서만 온다.
func NormalizeDirectWorkType(s string) string {
	switch strings.TrimSpace(s) {
	case WBWorkSupport:
		return WBWorkSupport
	case WBWorkSales:
		return WBWorkSales
	case WBWorkProjectWork:
		return WBWorkProjectWork
	default:
		return WBWorkAdmin
	}
}
