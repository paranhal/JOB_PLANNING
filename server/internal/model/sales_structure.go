package model

import (
	"strings"
	"time"
)

// 95-264: 영업 「수행 구조」(단계 › 하부 업무 › 작업 계획). 기존 영업 단계(발굴·제안·입찰)와 연동하지 않는다.
// 이 파일은 DB 를 모르는 순수 함수만 둔다. 진행 판정은 모두 여기서 하고, 화면·저장소는 결과만 쓴다.

const (
	SSAuto = "auto"
	SSDone = "done"
	SSHold = "hold"

	SSModeTask = "task" // 활동 연결·직접 완료로 판정
	SSModeSite = "site" // 대상 사이트 방문으로 판정

	SSStateWait = "wait"
	SSStateRun  = "run"
	SSStateDone = "done"
	SSStateHold = "hold"

	// SSSoonDays 기한까지 이 일수 이내면 「임박」(화면 표시만).
	SSSoonDays = 3
	// SSActivityPct 활동만 연결된 하부 업무의 진행률. 완료는 직접 체크해야 100%.
	SSActivityPct = 50
)

type SalesPhase struct {
	PhaseID   string
	SalesID   string
	Name      string
	SortOrder int
	Weight    int
	PlanStart string
	PlanEnd   string
	Status    string
	Note      string
	CreatedBy string
	Packages  []SalesPackage
	View      SalesPhaseView
}

type SalesPackage struct {
	PackageID    string
	PhaseID      string
	SalesID      string
	Name         string
	SortOrder    int
	Weight       int
	TrackMode    string
	DueDate      string
	AssigneeUID  string
	AssigneeName string
	Status       string
	DoneDate     string
	NextNote     string
	ActCount     int // 연결된 실적 활동 수(예정 활동 제외)
	ActTotal     int // 연결된 활동 전체(삭제 가능 여부)
	SitesTotal   int
	SitesDone    int
	LatePlans    int
	Plans        []SalesPlan // site 모드 하부 업무의 작업 계획
	View         SalesPackageView
}

// SalesPlan 작업 계획(site 모드 하부 업무 아래). 대상 사이트의 방문으로 진행을 센다.
type SalesPlan struct {
	PlanID     string
	PackageID  string
	SalesID    string
	Name       string
	DueDate    string
	SortOrder  int
	Sites      []SalesPlanSite
	SitesTotal int // 제외 사이트는 뺀 분모
	SitesDone  int
	Pct        int
	AllVisited bool
	Late       bool
	LateDays   int
}

type SalesPlanSite struct {
	CustomerID  string
	Name        string
	NameMissing bool
	Excluded    bool
	Visited     bool
}

// SalesPlanProgress 작업 계획 한 건의 진행·지연을 판정한다(순수 함수). 분모 0이면 Pct 0, AllVisited false.
func SalesPlanProgress(dueDate string, total, done int, today string) (pct int, all bool, late bool, lateDays int) {
	if total > 0 {
		pct = done * 100 / total
		all = done >= total
	}
	if !all && dueDate != "" && dueDate < today {
		late = true
		if a, ok := ParseAppDay(dueDate); ok {
			if b, ok2 := ParseAppDay(today); ok2 {
				lateDays = int(b.Sub(a).Hours() / 24)
			}
		}
	}
	return
}

func ValidSSStatus(v string) bool {
	switch strings.TrimSpace(v) {
	case SSAuto, SSDone, SSHold:
		return true
	}
	return false
}

func ValidSSMode(v string) bool {
	v = strings.TrimSpace(v)
	return v == SSModeTask || v == SSModeSite
}

// SalesActivityPerformed 활동이 실적(오늘까지)인가. 오늘 이후 날짜의 예정 활동은 아니다.
// 기존 DeriveSalesActivityStatus 를 그대로 쓴다(새 기준을 만들지 않는다).
func SalesActivityPerformed(a SalesActivity, today string) bool {
	return DeriveSalesActivityStatus(a, nil, today) != ActStatusPlanned
}

// SalesPackageInput 하부 업무 상태 판정 입력.
type SalesPackageInput struct {
	Status    string
	TrackMode string
	DueDate   string
	ActCount  int // 연결 실적 활동 수
	// site 모드: 제외된 사이트를 뺀 대상·방문 완료 수, 기한이 지난 계획 중 미방문 사이트가 남은 계획 수
	SitesTotal int
	SitesDone  int
	LatePlans  int
}

// SalesPackageView 하부 업무 판정 결과.
type SalesPackageView struct {
	State      string // wait|run|done|hold
	Label      string // 대기|진행|완료|보류
	Pct        int
	Late       bool
	LateDays   int // 지연 일수(D+n 의 n)
	Soon       bool
	AllVisited bool // site 모드에서 대상 전부 방문(자동 완료 제안)
	SiteMode   bool
	DaysToDue  int // 기한까지 남은 일수(기한 없으면 0)
	HasDue     bool
}

func ssLabel(state string) string {
	switch state {
	case SSStateDone:
		return "완료"
	case SSStateHold:
		return "보류"
	case SSStateRun:
		return "진행"
	}
	return "대기"
}

func ssDayDiff(later, earlier string) int {
	a, ok1 := ParseAppDay(later)
	b, ok2 := ParseAppDay(earlier)
	if !ok1 || !ok2 {
		return 0
	}
	return int(a.Sub(b).Round(24*time.Hour) / (24 * time.Hour))
}

// PackageState 지시서 §4-1.
func PackageState(in SalesPackageInput, today string) SalesPackageView {
	v := SalesPackageView{SiteMode: in.TrackMode == SSModeSite, HasDue: strings.TrimSpace(in.DueDate) != ""}
	// 값(보류일 때 「현재값 유지」에도 쓴다)
	switch {
	case v.SiteMode:
		if in.SitesTotal > 0 {
			v.Pct = in.SitesDone * 100 / in.SitesTotal
			if v.Pct > 100 {
				v.Pct = 100
			}
		}
		v.AllVisited = in.SitesTotal > 0 && in.SitesDone >= in.SitesTotal
	default:
		if in.ActCount > 0 {
			v.Pct = SSActivityPct
		}
	}
	switch strings.TrimSpace(in.Status) {
	case SSDone:
		v.State, v.Pct = SSStateDone, 100
	case SSHold:
		v.State = SSStateHold
	default:
		if v.Pct > 0 {
			v.State = SSStateRun
		} else {
			v.State = SSStateWait
		}
	}
	v.Label = ssLabel(v.State)
	// 지연·임박: 완료·보류는 제외
	if v.State == SSStateDone || v.State == SSStateHold {
		return v
	}
	if v.HasDue {
		v.DaysToDue = ssDayDiff(in.DueDate, today)
		if strings.TrimSpace(in.DueDate) < strings.TrimSpace(today) {
			v.Late, v.LateDays = true, -v.DaysToDue
		} else if v.DaysToDue <= SSSoonDays {
			v.Soon = true
		}
	}
	if in.LatePlans > 0 && !v.Late {
		v.Late = true
	}
	return v
}

// SalesPhaseView 단계 판정 결과.
type SalesPhaseView struct {
	State    string
	Label    string
	HasPct   bool
	Pct      int
	Late     bool
	LateDays int
	LateKids int // 지연 하부 업무 수
}

// PhaseProgress 지시서 §4-3. weights 는 하부 업무 weight(0 이하는 1).
func PhaseProgress(status, planEnd, today string, pkgs []SalesPackage) SalesPhaseView {
	var v SalesPhaseView
	var w, sum int
	allDone, anyRun, active := true, false, 0
	for _, k := range pkgs {
		if k.View.Late {
			v.LateKids++
		}
		if k.View.State == SSStateHold {
			continue
		}
		active++
		kw := k.Weight
		if kw <= 0 {
			kw = 1
		}
		w += kw
		sum += kw * k.View.Pct
		if k.View.State != SSStateDone {
			allDone = false
		}
		if k.View.State == SSStateRun || k.View.State == SSStateDone {
			anyRun = true
		}
	}
	if w > 0 {
		v.HasPct, v.Pct = true, (sum+w/2)/w
	}
	switch strings.TrimSpace(status) {
	case SSDone:
		v.State = SSStateDone
	case SSHold:
		v.State = SSStateHold
	default:
		switch {
		case active > 0 && allDone:
			v.State = SSStateDone
		case anyRun:
			v.State = SSStateRun
		default:
			v.State = SSStateWait
		}
	}
	if v.State == SSStateDone {
		v.HasPct, v.Pct = true, 100
	}
	v.Label = ssLabel(v.State)
	pe := strings.TrimSpace(planEnd)
	if pe != "" && v.State != SSStateDone && v.State != SSStateHold && pe < strings.TrimSpace(today) {
		v.Late = true
		v.LateDays = -ssDayDiff(pe, today)
	}
	return v
}

// SalesStructureSummary 영업 건 전체 요약. 단계가 없으면 Has=false(화면에 아무것도 안 그린다).
type SalesStructureSummary struct {
	Has         bool
	Pct         int
	HasPct      bool
	PhasesDone  int
	PhasesTotal int
	LateCount   int // 지연 하부 업무 수 + 지연 단계 수
}

func SummarizeSalesStructure(phases []SalesPhase) SalesStructureSummary {
	var s SalesStructureSummary
	if len(phases) == 0 {
		return s
	}
	s.Has, s.PhasesTotal = true, len(phases)
	var w, sum int
	for _, p := range phases {
		if p.View.State == SSStateDone {
			s.PhasesDone++
		}
		s.LateCount += p.View.LateKids
		if p.View.Late {
			s.LateCount++
		}
		if p.View.State == SSStateHold || !p.View.HasPct {
			continue
		}
		pw := p.Weight
		if pw <= 0 {
			pw = 1
		}
		w += pw
		sum += pw * p.View.Pct
	}
	if w > 0 {
		s.HasPct, s.Pct = true, (sum+w/2)/w
	}
	return s
}

// SalesPlanLate 작업 계획 지연: 기한이 지났고 미방문 사이트가 남아 있다.
func SalesPlanLate(due string, total, done int, today string) bool {
	due = strings.TrimSpace(due)
	return due != "" && total > done && due < strings.TrimSpace(today)
}

// SalesStructureNameOK 단계·하부 업무·작업 계획 이름(100자까지).
func SalesStructureNameOK(kind, name string) (string, error) {
	switch kind {
	case "phase":
		return PhaseNameOK(name)
	case "plan":
		return PlanNameOK(name)
	}
	return PackageNameOK(name)
}

// SalesStructureDatesOK 시작·종료(또는 기한) 날짜 검사. 종료가 시작보다 빠르면 거부.
func SalesStructureDatesOK(start, end string) (string, string, error) {
	ps, pe, _, _, err := PhaseDatesOK(start, end, "", "")
	return ps, pe, err
}

// SalesStructureWeight 1~100 으로 보정. 비어 있으면 1.
func SalesStructureWeight(v int) int {
	if v < 1 {
		return 1
	}
	if v > 100 {
		return 100
	}
	return v
}
