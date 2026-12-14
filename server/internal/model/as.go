package model

import (
	"strings"
	"time"
)

// ASReceipt AS 접수 (기획서 §8)
type ASReceipt struct {
	ASID               string     `json:"as_id"`
	ASNumber           string     `json:"as_number"` // 자동생성 (AS-202600001)
	ReceiptDatetime    time.Time  `json:"receipt_datetime"`
	CustomerID         string     `json:"customer_id"`
	AssetID            string     `json:"asset_id"`
	ReceiptChannel     string     `json:"receipt_channel"` // 전화, 이메일, 방문, 협력사요청
	Requester          string     `json:"requester"`       // 요청자 실명
	Symptom            string     `json:"symptom"`         // 증상내용
	Urgency            string     `json:"urgency"`         // 상, 중, 하
	Priority           string     `json:"priority"`
	RequesterType      string     `json:"requester_type"` // 고객직접, 제조사, 협력사 등
	RequesterName      string     `json:"requester_name"`
	AssignedTo         string     `json:"assigned_to"`                 // 배정 담당자 표시명 (우리 직원)
	AssignedUserID     string     `json:"assigned_user_id"`            // 배정 사용자 ID
	ExternalAssignee   string     `json:"external_assignee,omitempty"` // 외부 협력사 담당자. assignee 에 넣지 않는다. §44.8.3
	ReceivedBy         string     `json:"received_by"`                 // 접수자
	VisitScheduledDate string     `json:"visit_scheduled_date"`        // 예정업무일 (YYYY-MM-DD, 선택)
	ScheduleConfirmed  bool       `json:"schedule_confirmed"`          // 일정 확정 시 진행중
	Status             string     `json:"status"`                      // 접수, 담당자배정, 진행중, 보류, 이관, 접수취소, 완료, 종료
	StartDatetime      *time.Time `json:"start_datetime"`
	CompleteDatetime   *time.Time `json:"complete_datetime"`
	VisitDate          string     `json:"visit_date"`          // §4.7 현장 방문일 YYYY-MM-DD. start_datetime 과 별개
	ProcessType        string     `json:"process_type"`        // 원격지원, 방문, 교체 등
	ProcessTypeReason  string     `json:"process_type_reason"` // §4.7 처리유형 미정 사유
	WorkPlace          string     `json:"work_place"`          // office=내근, field=외근
	CauseType          string     `json:"cause_type"`          // HW고장, SW오류, 네트워크 등 (통계용 코드)
	CauseDetail        string     `json:"cause_detail"`        // 장애원인 서술. cause_type 과 별개 (§12.10.4)
	CauseCat1          string     `json:"cause_cat1"`          // 원인분류 1차. §34.3.3
	CauseCat2          string     `json:"cause_cat2"`
	CauseCat3          string     `json:"cause_cat3"`
	CauseCat1Custom    string     `json:"cause_cat1_custom,omitempty"` // 1차=custom 일 때 직접 입력. 95-44
	CauseCatLabel      string     `json:"cause_cat_label,omitempty"`   // 표시용. DB 아님.
	Conclusion         string     `json:"conclusion"`   // 결론 서술. 보고서용 초안·수정 (§12.10.4)
	ActionTaken        string     `json:"action_taken"` // 조치내용
	PartsUsed          string     `json:"parts_used"`
	IsRecurrence       bool       `json:"is_recurrence"`    // 재발여부
	IsReopen           bool       `json:"is_reopen"`        // 재접수여부 (완료 건의 동일 증상 재접수)
	ParentASID         string     `json:"parent_as_id"`     // 재접수·이관후속의 원 접수
	ReopenReason       string     `json:"reopen_reason"`    // 재접수 사유
	FollowupNote       string     `json:"followup_note"`    // 이관후속 「추가 접수 내용」. §34.3.5
	ResultCode         string     `json:"result_code"`      // 완료, 타사이관, 재방문필요
	TransferDetail     string     `json:"transfer_detail"`  // completed | waiting
	ConfirmTarget      string     `json:"confirm_target"`   // 확인대상자
	ConfirmContact     string     `json:"confirm_contact"`  // 연락처
	RevisitReason      string     `json:"revisit_reason"`   // 재방문 사유 (재방문필요 시)
	HoldReason         string     `json:"hold_reason"`      // 보류 사유
	HoldNextAction     string     `json:"hold_next_action"` // 보류 시 선택: action|transfer|cancel
	CancelDatetime     *time.Time `json:"cancel_datetime"`  // 접수취소 일자
	CustomerConfirmer  string     `json:"customer_confirmer"`
	ConfirmDatetime    *time.Time `json:"confirm_datetime"`
	FollowupAction     string     `json:"followup_action"`  // 후속조치
	ReplaceReview      bool       `json:"replace_review"`   // 교체검토여부
	ProjectID          string     `json:"project_id"`       // 사업 귀속. 생성·수정 시 ResolveProjectID로 저장 (§16.6.9)
	ReceiptGroupID     string     `json:"receipt_group_id"` // 함께 접수한 건 묶음. §34.2.1
	UrgencyReason      string     `json:"urgency_reason"`   // 긴급 사유 코드. §34.2.2
	UrgencyReasonNote  string     `json:"urgency_reason_note"`
	MovedTaskID        string     `json:"moved_task_id,omitempty"` // 행정/지원으로 옮긴 업무. §48.4
	OrgID              string     `json:"org_id,omitempty"`
	CreatedByUserID    string     `json:"created_by_user_id,omitempty"`
	CreatedByName      string     `json:"created_by_name,omitempty"`
	WorkGroupID        string     `json:"work_group_id,omitempty"`
	WorkGroupName      string     `json:"work_group_name,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`

	// JOIN용
	OrgName         string `json:"org_name,omitempty"`
	ProductName     string `json:"product_name,omitempty"`
	InstallLocation string `json:"install_location,omitempty"` // 연결 자산의 설치위치
}

// ASHistoryItem 기관·자산 AS 이력 리스트
type ASHistoryItem struct {
	ASID         string `json:"as_id"`
	ASNumber     string `json:"as_number"`
	ReceiptDate  string `json:"receipt_date"`  // YYYY-MM-DD
	VisitDate    string `json:"visit_date"`    // 방문/예정업무일
	CompleteDate string `json:"complete_date"` // 최종완료일
	Visitor      string `json:"visitor"`       // 방문자(처리담당)
	Symptom      string `json:"symptom"`
	ActionTaken  string `json:"action_taken"`
	DurationText string `json:"duration_text"` // 접수→완료 소요기간
	Status       string `json:"status,omitempty"`
	StatusLabel  string `json:"status_label,omitempty"`
	Kind         string `json:"kind,omitempty"` // as | factory_repair
	FactoryFrom  string `json:"factory_from,omitempty"`
	FactoryTo    string `json:"factory_to,omitempty"`
	Affected     bool   `json:"affected,omitempty"` // 95-201 영향 장비로 연결된 접수(주 대상 자산이 아님)
}

// CustomerOpenItem 접수 화면 미완료 띠 한 줄. AS와 정기점검 방문을 함께 담는다. §64.2
type CustomerOpenItem struct {
	Kind      string `json:"kind"` // as | mnt
	ItemKey   string `json:"item_key"`
	ID        string `json:"id"`
	Number    string `json:"number"`
	Title     string `json:"title"`
	Assignee  string `json:"assignee"`
	VisitDate string `json:"visit_date"`
	Status    string `json:"status"`
	Href      string `json:"href"`
}

// ASProcess AS 처리 이력 (접수 1건에 N개 처리 기록 가능)
type ASProcess struct {
	ProcessID       string    `json:"process_id"`
	ProcessNumber   string    `json:"process_number"`
	ASID            string    `json:"as_id"`
	ProcessDatetime time.Time `json:"process_datetime"`
	Worker          string    `json:"worker"`
	WorkType        string    `json:"work_type"`
	CauseType       string    `json:"cause_type,omitempty"`
	WorkContent     string    `json:"work_content"`
	PartsUsed       string    `json:"parts_used"`
	TimeSpent       int       `json:"time_spent"` // 분 단위
	Notes           string    `json:"notes"`
	ResultCode      string    `json:"result_code"`      // 이 회차 조치 결과
	TransferDetail  string    `json:"transfer_detail"`  // completed | waiting
	NextActionDate  string    `json:"next_action_date"` // 다음 작업 예정일
	WaitReason      string    `json:"wait_reason"`      // 대기·재방문 사유
	PrepNotes       string    `json:"prep_notes"`       // 재방문 준비사항
	ActedByUserID   string    `json:"acted_by_user_id,omitempty"`
	ActedByName     string    `json:"acted_by_name,omitempty"`
	OnBehalf        bool      `json:"on_behalf,omitempty"`
}

// ActorLabel 조치 이력 표시. 대체 입력이면 「담당자 (대체 입력: 입력자)」.
func (p ASProcess) ActorLabel() string {
	return OnBehalfLabel(p.Worker, p.ActedByName, p.OnBehalf)
}

// OnBehalfLabel 담당자 표시. 본인 입력이면 담당자만, 대리면 「홍길동 (대체 입력: 김팀장)」.
func OnBehalfLabel(owner, actor string, onBehalf bool) string {
	w := strings.TrimSpace(owner)
	if onBehalf {
		if a := strings.TrimSpace(actor); a != "" {
			if w == "" {
				return "(대체 입력: " + a + ")"
			}
			return w + " (대체 입력: " + a + ")"
		}
	}
	return w
}

// ASListItem AS 목록 표시용
type ASListItem struct {
	ASID               string       `json:"as_id"`
	ASNumber           string       `json:"as_number"`
	ReceiptDatetime    time.Time    `json:"receipt_datetime"`
	OrgName            string       `json:"org_name"`
	ProductName        string       `json:"product_name"`
	Symptom            string       `json:"symptom"`
	Urgency            string       `json:"urgency"`
	Status             string       `json:"status"`
	AssignedTo         string       `json:"assigned_to"`
	DaysElapsed        int          `json:"days_elapsed"`            // 경과일: 완료=완료일−접수일, 미완료=오늘−접수일
	VisitScheduledDate string       `json:"visit_scheduled_date"`    // 예정업무일 YYYY-MM-DD
	VisitDaysOverdue   int          `json:"visit_days_overdue"`      // 방문일 기준 경과(오늘-예정일, 양수=지남)
	VisitDone          bool         `json:"visit_done"`              // 예정일 이후 방문(처리) 이력이 있음 — 경과가 아니라 다음 일정 미정
	UpcomingScheduled  bool         `json:"upcoming_scheduled"`      // 95-269: 방문예정일이 아직 안 된 배정·진행 건 → 「진행예정」으로 표시(저장 상태는 그대로)
	IsReopen           bool         `json:"is_reopen"`               // 완료 건의 동일 증상 재접수
	ParentASID         string       `json:"parent_as_id,omitempty"`  // 재접수·이관후속 원 건
	WorkChildren       []ASWorkItem `json:"work_children,omitempty"` // 목록 들여쓰기용 하부업무
	PhotoCount         int          `json:"photo_count,omitempty"`   // 접수 사진 수 (목록 뱃지)
	SplitTaskCount     int          `json:"split_task_count,omitempty"` // 분리 업무 수. 원 업무 포함. 없으면 0
	GroupSize          int          `json:"group_size,omitempty"`    // 함께 접수한 건 수. 2 이상이면 🔗. §34.2.1
	UrgencyReason      string       `json:"urgency_reason,omitempty"`
	UrgencyReasonNote  string       `json:"urgency_reason_note,omitempty"`
	WorkGroupID          string       `json:"work_group_id,omitempty"`
	WorkGroupName        string       `json:"work_group_name,omitempty"`
	CanDelete            bool         `json:"can_delete,omitempty"`
	DeleteKey            string       `json:"delete_key,omitempty"`
	DeleteDisabledReason string       `json:"delete_disabled_reason,omitempty"`
}

// ASWorkItem 접수 하부 확인·재방문 업무 ({접수번호}-Wnn).
// 담당자·완료는 원 접수와 독립이다(원 접수는 참조만).
type ASWorkItem struct {
	WorkID            string    `json:"work_id"`
	WorkNumber        string    `json:"work_number"`
	ASID              string    `json:"as_id"`
	WorkKind          string    `json:"work_kind"` // confirm | revisit | support
	ScheduledDate     string    `json:"scheduled_date"`
	ScheduleConfirmed bool      `json:"schedule_confirmed"`
	ConfirmTarget     string    `json:"confirm_target"`
	ConfirmContact    string    `json:"confirm_contact"`
	AssignedTo        string    `json:"assigned_to"`
	AssignedUserID    string    `json:"assigned_user_id"`
	Status            string    `json:"status"` // open | done
	Notes             string    `json:"notes"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// WorkKind labels
const (
	WorkKindConfirm = "confirm"
	WorkKindRevisit = "revisit"
)

func WorkKindLabel(kind string) string {
	switch kind {
	case WorkKindConfirm:
		return "확인"
	case WorkKindRevisit:
		return "재방문"
	case WorkKindSupport:
		return "지원"
	default:
		return kind
	}
}

// ASStats AS 현황 통계
type ASStats struct {
	TotalReceived   int `json:"total_received"`
	Assigned        int `json:"assigned"` // 담당자 배정
	InProgress      int `json:"in_progress"`
	Completed       int `json:"completed"` // 대시보드: 오늘 완료
	Overdue         int `json:"overdue"`   // 접수 지연(3일↑)
	TodayReceived   int `json:"today_received"`
	WeekReceived    int `json:"week_received"`    // 월~일 주간 접수
	WeekCompleted   int `json:"week_completed"`   // 월~일 주간 완료
	VisitPast       int `json:"visit_past"`       // 진행중 · 예정일 < 오늘 · 방문 이력 없음
	VisitDoneOpen   int `json:"visit_done_open"`  // 진행중 · 예정일 < 오늘 · 이미 다녀옴(다음 일정 미정)
	VisitToday      int `json:"visit_today"`      // 진행중 · 예정일 = 오늘
	VisitUpcoming   int `json:"visit_upcoming"`   // 진행중 · 예정일 > 오늘
	TransferOverdue int `json:"transfer_overdue"` // 이관 · 회신확인일 없음/경과
}

// AssigneeDashStats 대시보드 담당자별 주간/일간 지표
type AssigneeDashStats struct {
	UserID          string  `json:"user_id"`
	Name            string  `json:"name"`
	Username        string  `json:"username"`
	WeekInProgress  int     `json:"week_in_progress"`  // 이번 주 접수분 중 미완료
	WeekCompleted   int     `json:"week_completed"`    // 이번 주 완료 합계
	DayAvgCompleted float64 `json:"day_avg_completed"` // 일평균 완료(주간완료÷월~오늘 일수)
	DayCompleted    int     `json:"day_completed"`     // 오늘 완료(참고)
	Overdue         int     `json:"overdue"`           // 지연(전체)
}

const (
	WorkPlaceOffice = "office" // 내근
	WorkPlaceField  = "field"  // 외근
)

// WorkPlaceLabel 조치 근무구분 표시.
func WorkPlaceLabel(s string) string {
	switch strings.TrimSpace(s) {
	case WorkPlaceOffice, "내근":
		return "내근"
	case WorkPlaceField, "외근":
		return "외근"
	default:
		return ""
	}
}

// PartialConclusionPrefix 추가조치 필요(partial) 결론 초안 머리말. §12.10.4 v2.12
const PartialConclusionPrefix = "(부분 조치) "

// BuildASConclusionDraft 완료 시 결론 초안. 빈 칸은 그대로 두고 문장을 강제하지 않는다. §12.10.4
func BuildASConclusionDraft(causeDetail, symptom, workContent string) string {
	causeDetail = strings.TrimSpace(causeDetail)
	symptom = strings.TrimSpace(symptom)
	workContent = strings.TrimSpace(workContent)
	if causeDetail == "" && symptom == "" && workContent == "" {
		return ""
	}
	if symptom == "" {
		symptom = "해당"
	}
	if workContent == "" {
		workContent = "조치"
	}
	if causeDetail == "" {
		return symptom + " 문제가 발생했고, " + workContent + "하여 정상작동하는 것으로 확인됨."
	}
	return causeDetail + koreanEuro(causeDetail) + " " + symptom + " 문제가 발생했고, " + workContent + "하여 정상작동하는 것으로 확인됨."
}

// BuildASConclusionDraftForResult 결과코드에 맞춘 초안. partial 은 「(부분 조치)」로 시작한다. §12.10.4 v2.12
func BuildASConclusionDraftForResult(resultCode, causeDetail, symptom, workContent string) string {
	d := BuildASConclusionDraft(causeDetail, symptom, workContent)
	if d == "" {
		return ""
	}
	if resultCode == ResultPartial {
		return PartialConclusionPrefix + d
	}
	return d
}

// ASConclusionDraftFrom 접수·조치 이력으로 결론 초안. 보고서 미리보기(§12.10.4 · §34.1③)에서 쓴다.
func ASConclusionDraftFrom(as *ASReceipt, processes []ASProcess) string {
	if as == nil {
		return ""
	}
	work := strings.TrimSpace(as.ActionTaken)
	if work == "" {
		for i := len(processes) - 1; i >= 0; i-- {
			if s := strings.TrimSpace(processes[i].WorkContent); s != "" {
				work = s
				break
			}
		}
	}
	return BuildASConclusionDraftForResult(as.ResultCode, as.CauseDetail, as.Symptom, work)
}

// koreanEuro 받침에 따라 (으)로.
func koreanEuro(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) == 0 {
		return "로"
	}
	last := r[len(r)-1]
	if last < 0xAC00 || last > 0xD7A3 {
		return "로"
	}
	jong := (last - 0xAC00) % 28
	if jong == 0 || jong == 8 { // 없음 · ㄹ
		return "로"
	}
	return "으로"
}

// NormalizeWorkPlace office/field 만 허용.
func NormalizeWorkPlace(s string) string {
	switch strings.TrimSpace(s) {
	case WorkPlaceOffice, "내근":
		return WorkPlaceOffice
	case WorkPlaceField, "외근":
		return WorkPlaceField
	default:
		return ""
	}
}

// IsTransferFollowup 이관하면서 우리 몫이 남아 새로 만든 건. §34.3.5
// 재접수(IsReopen)와 구분한다. parent_as_id 만으로는 알 수 없다.
func (as *ASReceipt) IsTransferFollowup() bool {
	if as == nil {
		return false
	}
	return strings.TrimSpace(as.ParentASID) != "" && !as.IsReopen
}

// PreserveTransferFollowupClone 이관후속 건의 복제 필드(기관·자산·요청자·채널·증상)를 되돌린다.
func (as *ASReceipt) PreserveTransferFollowupClone(src *ASReceipt) {
	if as == nil || src == nil || !src.IsTransferFollowup() {
		return
	}
	as.CustomerID = src.CustomerID
	as.AssetID = src.AssetID
	as.Requester = src.Requester
	as.RequesterType = src.RequesterType
	as.RequesterName = src.RequesterName
	as.ReceiptChannel = src.ReceiptChannel
	as.Symptom = src.Symptom
}

// IsTransferFollowup 목록 뱃지 「이관후속」. 재접수와 섞지 않는다. §34.3.5
func (it ASListItem) IsTransferFollowup() bool {
	return strings.TrimSpace(it.ParentASID) != "" && !it.IsReopen
}

const (
	CodeGroupClassifyHint   = "work_classify_hint"
	CodeValueClassifyBanner = "banner"
	ClassifyHintDefault     = "고객이 고장·오류를 알려 온 것 = AS      계약된 주기 점검 = 정기점검\n그 밖의 요청·작업·내부 업무 = 행정/지원\n예) DB 서버 IP 수정 · 납품 전 태그 테스트 · 웹 접근성 오류 점검 · 기능 연동 작업 → 행정/지원"
)
