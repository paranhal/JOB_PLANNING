package model

import "testing"

const ssToday = "2026-12-10"

func TestPackageStateCases(t *testing.T) {
	cases := []struct {
		name  string
		in    SalesPackageInput
		state string
		pct   int
		late  bool
		soon  bool
	}{
		{"직접 완료", SalesPackageInput{Status: SSDone, TrackMode: SSModeTask, DueDate: "2026-12-01"}, SSStateDone, 100, false, false},
		{"보류는 지연 제외", SalesPackageInput{Status: SSHold, TrackMode: SSModeTask, DueDate: "2026-12-01", ActCount: 1}, SSStateHold, 50, false, false},
		{"활동 0건 대기", SalesPackageInput{TrackMode: SSModeTask, DueDate: "2026-12-30"}, SSStateWait, 0, false, false},
		{"활동 1건 진행 50%", SalesPackageInput{TrackMode: SSModeTask, ActCount: 1, DueDate: "2026-12-30"}, SSStateRun, 50, false, false},
		{"활동 여러 건도 50%", SalesPackageInput{TrackMode: SSModeTask, ActCount: 7}, SSStateRun, 50, false, false},
		{"기한 지남 미완료 지연", SalesPackageInput{TrackMode: SSModeTask, DueDate: "2026-12-09"}, SSStateWait, 0, true, false},
		{"기한 당일은 지연 아님·임박", SalesPackageInput{TrackMode: SSModeTask, DueDate: "2026-12-10"}, SSStateWait, 0, false, true},
		{"3일 이내 임박", SalesPackageInput{TrackMode: SSModeTask, ActCount: 1, DueDate: "2026-12-13"}, SSStateRun, 50, false, true},
		{"4일은 임박 아님", SalesPackageInput{TrackMode: SSModeTask, DueDate: "2026-12-14"}, SSStateWait, 0, false, false},
		{"기한 없음", SalesPackageInput{TrackMode: SSModeTask}, SSStateWait, 0, false, false},
		{"완료는 지연 아님", SalesPackageInput{Status: SSDone, DueDate: "2026-01-01"}, SSStateDone, 100, false, false},
		{"사이트 0곳 대기", SalesPackageInput{TrackMode: SSModeSite, DueDate: "2027-01-15"}, SSStateWait, 0, false, false},
		{"사이트 일부 방문", SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 4, SitesDone: 1}, SSStateRun, 25, false, false},
		{"사이트 전부 방문은 자동 완료 아님", SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 3, SitesDone: 3}, SSStateRun, 100, false, false},
		{"사이트 계획 기한 지남", SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 4, SitesDone: 1, DueDate: "2027-01-15", LatePlans: 1}, SSStateRun, 25, true, false},
	}
	for _, c := range cases {
		v := PackageState(c.in, ssToday)
		if v.State != c.state || v.Pct != c.pct || v.Late != c.late || v.Soon != c.soon {
			t.Errorf("%s: got %+v", c.name, v)
		}
	}
	if v := PackageState(SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 3, SitesDone: 3}, ssToday); !v.AllVisited {
		t.Error("전부 방문이면 완료 제안(AllVisited)")
	}
	if v := PackageState(SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 3, SitesDone: 2}, ssToday); v.AllVisited {
		t.Error("일부 방문은 완료 제안 아님")
	}
	if v := PackageState(SalesPackageInput{TrackMode: SSModeTask, DueDate: "2026-12-05"}, ssToday); v.LateDays != 5 {
		t.Errorf("D+5 기대: %d", v.LateDays)
	}
	if v := PackageState(SalesPackageInput{Status: SSDone, TrackMode: SSModeSite, SitesTotal: 4, SitesDone: 0, LatePlans: 2}, ssToday); v.Late {
		t.Error("완료는 계획이 늦어도 지연 아님")
	}
}

func pk(w int, in SalesPackageInput) SalesPackage {
	return SalesPackage{Weight: w, View: PackageState(in, ssToday)}
}

func TestPhaseProgressWeightedAndStates(t *testing.T) {
	// 가중 평균: (1*100 + 2*50) / 3 = 66.67 → 67
	pkgs := []SalesPackage{pk(1, SalesPackageInput{Status: SSDone}), pk(2, SalesPackageInput{TrackMode: SSModeTask, ActCount: 1})}
	v := PhaseProgress(SSAuto, "", ssToday, pkgs)
	if !v.HasPct || v.Pct != 67 || v.State != SSStateRun {
		t.Fatalf("가중 평균 %+v", v)
	}
	// 보류는 평균에서 제외
	pkgs = append(pkgs, pk(5, SalesPackageInput{Status: SSHold, TrackMode: SSModeTask, ActCount: 1}))
	if v := PhaseProgress(SSAuto, "", ssToday, pkgs); v.Pct != 67 {
		t.Fatalf("보류 제외 %+v", v)
	}
	// 하부 업무 0개: 진행률 없음 「—」
	if v := PhaseProgress(SSAuto, "", ssToday, nil); v.HasPct || v.State != SSStateWait {
		t.Fatalf("하부 업무 0개 %+v", v)
	}
	// 모두 보류면 진행률 없음
	if v := PhaseProgress(SSAuto, "", ssToday, []SalesPackage{pk(1, SalesPackageInput{Status: SSHold})}); v.HasPct {
		t.Fatalf("전부 보류 %+v", v)
	}
	// 모든 하부 업무 완료 → 단계 완료(보류는 무시)
	done := []SalesPackage{pk(1, SalesPackageInput{Status: SSDone}), pk(1, SalesPackageInput{Status: SSDone}), pk(1, SalesPackageInput{Status: SSHold})}
	if v := PhaseProgress(SSAuto, "", ssToday, done); v.State != SSStateDone || v.Pct != 100 {
		t.Fatalf("전부 완료 %+v", v)
	}
	// 전부 대기 → 대기
	if v := PhaseProgress(SSAuto, "", ssToday, []SalesPackage{pk(1, SalesPackageInput{})}); v.State != SSStateWait || v.Pct != 0 {
		t.Fatalf("대기 %+v", v)
	}
	// 단계 직접 상태
	if v := PhaseProgress(SSDone, "2026-01-01", ssToday, nil); v.State != SSStateDone || v.Late {
		t.Fatalf("단계 완료는 지연 아님 %+v", v)
	}
	if v := PhaseProgress(SSHold, "2026-01-01", ssToday, nil); v.State != SSStateHold || v.Late {
		t.Fatalf("단계 보류는 지연 제외 %+v", v)
	}
	// 단계 plan_end 지남 + 미완료 → 지연
	if v := PhaseProgress(SSAuto, "2026-12-08", ssToday, []SalesPackage{pk(1, SalesPackageInput{})}); !v.Late || v.LateDays != 2 {
		t.Fatalf("단계 지연 %+v", v)
	}
	// 지연 하부 업무 수
	late := []SalesPackage{pk(1, SalesPackageInput{DueDate: "2026-12-01"}), pk(1, SalesPackageInput{DueDate: "2026-12-02"}), pk(1, SalesPackageInput{})}
	if v := PhaseProgress(SSAuto, "", ssToday, late); v.LateKids != 2 {
		t.Fatalf("지연 하부 업무 %d", v.LateKids)
	}
}

func TestSummarizeSalesStructure(t *testing.T) {
	if s := SummarizeSalesStructure(nil); s.Has {
		t.Fatal("단계 0개면 요약 없음")
	}
	mk := func(w int, st string, pkgs ...SalesPackage) SalesPhase {
		return SalesPhase{Weight: w, Status: st, Packages: pkgs, View: PhaseProgress(st, "", ssToday, pkgs)}
	}
	phases := []SalesPhase{
		mk(1, SSAuto, pk(1, SalesPackageInput{Status: SSDone})),                                            // 100, 완료
		mk(3, SSAuto, pk(1, SalesPackageInput{TrackMode: SSModeTask, ActCount: 1, DueDate: "2026-12-01"})), // 50, 지연 1
		mk(1, SSAuto), // 진행률 없음
		mk(9, SSHold, pk(1, SalesPackageInput{TrackMode: SSModeTask, ActCount: 1})), // 보류 제외
	}
	s := SummarizeSalesStructure(phases)
	// (1*100 + 3*50) / 4 = 62.5 → 63
	if !s.Has || !s.HasPct || s.Pct != 63 || s.PhasesDone != 1 || s.PhasesTotal != 4 || s.LateCount != 1 {
		t.Fatalf("요약 %+v", s)
	}
}

func TestSiteDenominatorExcludedAndPerPackage(t *testing.T) {
	// 사이트 분모는 저장소가 제외 사이트를 뺀 값을 넣는다. 같은 사이트가 두 하부 업무에 속해도 각각 독립.
	a := PackageState(SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 4, SitesDone: 2}, ssToday)
	b := PackageState(SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 2, SitesDone: 2}, ssToday)
	if a.Pct != 50 || b.Pct != 100 {
		t.Fatalf("독립 집계 %d %d", a.Pct, b.Pct)
	}
	// 제외로 분모가 0이 되면 대기(0%)
	if v := PackageState(SalesPackageInput{TrackMode: SSModeSite, SitesTotal: 0, SitesDone: 0}, ssToday); v.Pct != 0 || v.State != SSStateWait {
		t.Fatalf("분모 0 %+v", v)
	}
	if !SalesPlanLate("2026-12-09", 4, 3, ssToday) || SalesPlanLate("2026-12-09", 4, 4, ssToday) || SalesPlanLate("2026-12-10", 4, 0, ssToday) || SalesPlanLate("", 4, 0, ssToday) {
		t.Fatal("작업 계획 지연 판정")
	}
}

func TestSalesActivityPerformedUsesExistingStatus(t *testing.T) {
	past := SalesActivity{ActivityID: "a", SalesID: "s", ActivityDate: "2026-12-09"}
	future := SalesActivity{ActivityID: "b", SalesID: "s", ActivityDate: "2026-12-11"}
	if !SalesActivityPerformed(past, ssToday) || SalesActivityPerformed(future, ssToday) {
		t.Fatal("예정(미래) 활동은 실적이 아니다")
	}
}

func TestSalesStructureValidation(t *testing.T) {
	if _, err := SalesStructureNameOK("phase", "  "); err == nil {
		t.Error("빈 이름 거부")
	}
	if _, _, err := SalesStructureDatesOK("2026-12-10", "2026-12-01"); err == nil {
		t.Error("종료가 시작보다 빠르면 거부")
	}
	if SalesStructureWeight(0) != 1 || SalesStructureWeight(500) != 100 || SalesStructureWeight(7) != 7 {
		t.Error("weight 보정")
	}
}

func TestSalesPlanProgress264(t *testing.T) {
	cases := []struct {
		due         string
		total, done int
		today       string
		pct         int
		all, late   bool
		days        int
	}{
		{"", 0, 0, "2026-12-10", 0, false, false, 0},          // 분모 0: 완료 아님
		{"2020-01-01", 0, 0, "2026-12-10", 0, false, true, 0}, // 대상이 없어도 기한 경과면 지연(days 는 아래서 확인)
		{"2099-01-01", 4, 1, "2026-12-10", 25, false, false, 0},
		{"2026-12-01", 4, 2, "2026-12-10", 50, false, true, 9},
		{"2026-12-01", 4, 4, "2026-12-10", 100, true, false, 0}, // 전부 방문하면 지연 해소
	}
	for i, c := range cases {
		pct, all, late, days := SalesPlanProgress(c.due, c.total, c.done, c.today)
		if pct != c.pct || all != c.all || late != c.late || (c.days > 0 && days != c.days) {
			t.Fatalf("case %d: %d %v %v %d", i, pct, all, late, days)
		}
	}
}
