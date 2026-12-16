package model

// CompanyWeeklyPeriod 보고 기준일(월요일) 기준 전주·금주. §16.6.3
type CompanyWeeklyPeriod struct {
	Anchor           string // 기준 월요일 YYYY-MM-DD
	PrevFrom         string
	PrevTo           string // 포함 일요일
	PrevToEx         string
	ThisFrom         string
	ThisTo           string
	ThisToEx         string
	SheetNameDefault string // YY.M월N주(업무) — 화면에서 고칠 수 있는 기본값
	TitleE1          string
	PrevRangeLabel   string // 8.10(월)~8.16(일)
	ThisRangeLabel   string
	Year             int
	Month            int
	WeekN            int // 전주 월요일이 그 달의 몇 번째 월요일인가

	// 95-227: 실적 기간은 회의일 전주 월~일. 아직 지나지 않은 날은 집계에서 뺀다(임시 집계).
	// 최종 실적 종료일은 항상 일요일(PrevTo)이며, 일요일이 지난 뒤 집계하면 전체 주가 들어간다.
	Clipped          bool   // 오늘이 일요일 이전이라 PrevTo/PrevToEx 가 오늘까지로 잘렸다
	Future           bool   // 실적 시작일이 오늘보다 미래라 집계할 데이터가 없다
	EffectiveTo      string // 실제 집계 종료일(포함). 잘리지 않았으면 PrevTo
	WeekLabelActual  string // 실적 주 기준 「11월 4주차」
	WeekLabelMeeting string // 회의일 주 기준 「12월 1주차」
	HeaderLabel      string // 「실적 11.23(월)~11.29(일) · 회의일 11/30」(잘리면 「…~11.27(금) · 집계 중(오늘까지)」)
}

// CompanyWeeklyRow 엑셀 20~25행 초안. §16.6.5
type CompanyWeeklyRow struct {
	RowKey         string
	SheetRow       int
	Division       string
	Team           string
	NoLabel        string
	DisplayName    string
	ProjectID      string
	RowKind        string // project | activity | manual
	ActivityKind   string // asset | tech | mnt_as | ''
	Highlight      bool
	IsActive       bool
	MissingProject bool   // 404행처럼 대응 사업이 없음
	PrevText       string // F열
	PlanText       string // G열
	HelpText       string // H열 — 화면 직접 입력
	DecisionText   string // I열 — 화면 직접 입력
	MntDoneSites   int
	ASDoneCount    int
	MntPlanSites   int
	AutoDone       []CompanyWeeklyAutoLine // 자동 줄(키 포함). 화면 숨김·수정용
	AutoPlan       []CompanyWeeklyAutoLine
}

// CompanyWeeklyAutoLine 집계 줄 식별. 키=(종류, 대상 ID)
type CompanyWeeklyAutoLine struct {
	Key  string
	Text string
}

// IncompleteMntVisit 완료 표시가 없는 정기점검 방문. §68.6
type IncompleteMntVisit struct {
	VisitID   string
	OrgName   string
	VisitDate string
	PlanID    string
	ProjectID string
	Href      string
}

const (
	UnassignedReasonNoRow        = "no_row"
	UnassignedReasonNoProject    = "no_project"
	UnassignedReasonMatchPending = "match_pending"
	UnassignedReasonForeign      = "foreign_org"
)

// CompanyWeeklyUnassigned 어느 행에도 안 붙은 활동. §16.6.5 · §16.6.9
type CompanyWeeklyUnassigned struct {
	Kind           string // maintenance | as | admin
	KindLabel      string
	ID             string
	Title          string
	Date           string
	ProjectID      string
	ProjectName    string
	ProjectOrgID   string
	ProjectKind    string
	Href           string
	Bucket         string // prev | plan | carry
	BucketLabel    string
	Reason         string // no_row | no_project | match_pending | foreign_org
	MatchPending   bool
	Assignee       string
	AssigneeUserID string
	// ProductLabel 95-193: 어느 제품 업무인지(정기점검 제품, AS·행정/지원의 연결 자산). 알 수 없으면 비어 있다(추정하지 않는다).
	ProductLabel string
	// Summary 95-270: 업무 내용 첫 줄 요약(40자 내외). 줄 문구 「업무명 — 요약」에 쓴다. 정기점검·AS는 비어 있다.
	Summary string
}

// CompanyWeeklyUnassignedProject 보고서 행이 없는 사업 묶음.
type CompanyWeeklyUnassignedProject struct {
	ProjectID    string
	ProjectName  string
	ProjectOrgID string
	ProjectKind  string
	Count        int
	KindSummary  string
	Items        []CompanyWeeklyUnassigned
}

// CompanyWeeklyExclusion 미포함 후보가 빠진 이유(?debug=1). 95-34
type CompanyWeeklyExclusion struct {
	ID      string
	Kind    string
	Title   string
	Date    string
	Reasons string
}

// CompanyWeeklyStatItem 사업 카드 통계 박스 한 건. 95-146
type CompanyWeeklyStatItem struct {
	BoxKey    string
	ID        string
	Date      string
	Site      string
	Title     string
	Assignee  string
	Status    string
	Href      string
	ProjectID string
	WorkType  string
	Done      bool
}

// CompanyWeeklyStatBox 사업 카드 머리 아래 통계 박스 한 칸. 95-146
type CompanyWeeklyStatBox struct {
	Key   string
	Label string
	Done  int
	Total int
	Rate  string
	Items []CompanyWeeklyStatItem
}

// CompanyWeeklyDraft 전사 주간업무보고 초안 (시트 쓰기 전). §16.6.5~7
type CompanyWeeklyDraft struct {
	Period                 CompanyWeeklyPeriod
	Rows                   []CompanyWeeklyRow
	Unassigned             []CompanyWeeklyUnassigned
	UnassignedNoRow        []CompanyWeeklyUnassignedProject
	UnassignedNoRowTaskN   int
	UnassignedNoProject    []CompanyWeeklyUnassigned
	UnassignedMatchPending []CompanyWeeklyUnassigned
	UnassignedForeign      []CompanyWeeklyUnassignedProject
	UnassignedForeignTaskN int
	UnassignedMainN        int
	// 95-266: 등록된 보고 행(가상 행 제외)이 하나도 없는 조직이면 true. AddableProjects 는 그 조직 소유의 진행 중 사업 중 행이 없는 것.
	NoRegisteredRows bool
	AddableProjects  []CompanyWeeklyUnassignedProject
	IncompleteMnt          []IncompleteMntVisit
	DebugExclusions        []CompanyWeeklyExclusion
	ReportStatus           string
}
