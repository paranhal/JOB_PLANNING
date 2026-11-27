package repository

import (
	"path/filepath"
	"testing"
	"time"

	"customer-support/internal/appclock"
)

func d227(y, m, d int) time.Time { return time.Date(y, time.Month(m), d, 10, 0, 0, 0, time.Local) }

// 95-227: 실적 기간 = 회의일 전주 월~일, 종료일 = min(일요일, 실행일).
func Test95_227_ReportPeriodFor(t *testing.T) {
	// 11/27(금)에 열면 11/23~11/27, 집계 중
	p := ReportPeriodFor(d227(2026, 11, 30), d227(2026, 11, 27))
	if p.PrevFrom != "2026-11-23" || p.EffectiveTo != "2026-11-27" || p.PrevToEx != "2026-11-28" || !p.Clipped || p.Future {
		t.Fatalf("금요일 %+v", p)
	}
	if p.PrevTo != "2026-11-29" {
		t.Fatalf("최종 실적 종료일은 항상 일요일이다 %s", p.PrevTo)
	}
	if want := "실적 11.23(월)~11.27(금) · 집계 중(오늘까지) · 회의일 11/30"; p.HeaderLabel != want {
		t.Fatalf("헤더 %q", p.HeaderLabel)
	}
	// 일요일 당일 → 일요일까지 전체(잘리지 않음)
	p = ReportPeriodFor(d227(2026, 11, 30), d227(2026, 11, 29))
	if p.Clipped || p.PrevToEx != "2026-11-30" || p.EffectiveTo != "2026-11-29" {
		t.Fatalf("일요일 %+v", p)
	}
	// 회의 당일(월)·이후 → 전주 전체, 라벨 11.23(월)~11.29(일)
	p = ReportPeriodFor(d227(2026, 11, 30), d227(2026, 11, 30))
	if p.Clipped || p.PrevToEx != "2026-11-30" || p.HeaderLabel != "실적 11.23(월)~11.29(일) · 회의일 11/30" {
		t.Fatalf("회의일 %+v", p)
	}
	// 지정일이 수요일이면 그 주 월요일로 정규화
	p = ReportPeriodFor(d227(2026, 11, 25), d227(2026, 12, 20))
	if p.Anchor != "2026-11-23" || p.PrevFrom != "2026-11-16" || p.PrevTo != "2026-11-22" {
		t.Fatalf("정규화 %+v", p)
	}
	// 너무 먼 미래 주 → 데이터 없음
	p = ReportPeriodFor(d227(2026, 12, 7), d227(2026, 11, 27))
	if !p.Future || p.PrevToEx != p.PrevFrom {
		t.Fatalf("미래 주 %+v", p)
	}
	// 연 경계: D=2027-01-04 → 실적 12/28~1/3, 실적 12월 5주차 · 회의 1월 1주차
	p = ReportPeriodFor(d227(2027, 1, 4), d227(2027, 1, 10))
	if p.PrevFrom != "2026-12-28" || p.PrevTo != "2027-01-03" || p.WeekLabelActual != "12월 5주차" || p.WeekLabelMeeting != "1월 1주차" {
		t.Fatalf("연 경계 %+v", p)
	}
	// D=11/30 → 실적 11월 4주차 · 회의 12월 1주차
	p = ReportPeriodFor(d227(2026, 11, 30), d227(2026, 12, 1))
	if p.WeekLabelActual != "11월 4주차" || p.WeekLabelMeeting != "12월 1주차" {
		t.Fatalf("주차 라벨 %s / %s", p.WeekLabelActual, p.WeekLabelMeeting)
	}
	// WeeklyPlanWindow(이월·차주 구간)는 오늘로 자르지 않는다
	restore := appclock.SetFixed(d227(2026, 11, 24))
	defer restore()
	w := WeeklyPlanWindow(d227(2026, 11, 23))
	if w.WeekFrom != "2026-11-23" || w.WeekToEx != "2026-11-30" || w.PlanFrom != "2026-11-30" || w.PlanToEx != "2026-12-07" {
		t.Fatalf("계획 구간 %+v", w)
	}
}

// 정기점검 월은 실적 종료일(일요일)이 속한 달.
func Test95_227_MntMonthByEndDate(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "cw227.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	repo := NewStatsRepo(db)
	restore := appclock.SetFixed(d227(2026, 11, 27))
	defer restore()
	_, _, m, err := repo.CompanyMntMonthProgress("O01", d227(2026, 11, 23))
	if err != nil || m != 11 {
		t.Fatalf("11/23 주 %d %v", m, err)
	}
	// 4/27(월)~5/3(일): 목요일은 4월이지만 실적 종료일은 5월
	_, _, m, err = repo.CompanyMntMonthProgress("O01", d227(2026, 4, 27))
	if err != nil || m != 5 {
		t.Fatalf("월 걸침 주 %d %v", m, err)
	}
	// 6/29~7/5 류
	_, _, m, _ = repo.CompanyMntMonthProgress("O01", d227(2026, 6, 29))
	if m != 7 {
		t.Fatalf("6/29 주 %d", m)
	}
}

// 오늘 이후 날짜(미래 완료 입력)는 임시 집계에서 빼고, 날짜가 지나면 포함된다. 차주 구간은 유지.
func Test95_227_FutureDatedCompletionsExcludedUntilPassed(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "cw227b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active) VALUES ('C227','학교','학교',1)`,
		`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP227','사업','active','O03')`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,complete_datetime,status,org_id,project_id) VALUES
		 ('AA','RA','C227','2026-11-24 10:00:00','2026-11-25 14:00:00','completed','O03','WP227'),
		 ('AB','RB','C227','2026-11-24 10:00:00','2026-11-30 18:00:00','completed','O03','WP227')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	repo := NewStatsRepo(db)
	count := func(now time.Time, anchor time.Time) int {
		restore := appclock.SetFixed(now)
		defer restore()
		items, _, err := repo.ListCompanyWeeklyStatItems(CompanyWeeklyPeriod(anchor), "O03")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, it := range items {
			if it.BoxKey == "as" && it.Done {
				n++
			}
		}
		return n
	}
	// 11/27(금): 11/23~11/27 → 11/25 완료만 (11/30 완료 입력은 아직 미래)
	if n := count(d227(2026, 11, 27), d227(2026, 11, 30)); n != 1 {
		t.Fatalf("금요일 임시 집계 AS 완료 %d want 1", n)
	}
	// 회의 당일(11/30): 실적은 11/23~11/29 → 11/30 완료는 다음 주 실적
	if n := count(d227(2026, 11, 30), d227(2026, 11, 30)); n != 1 {
		t.Fatalf("회의일 AS 완료 %d want 1", n)
	}
	// 다음 주 보고서(회의일 12/7)를 12/2에 열면 11/30 완료가 들어온다
	if n := count(d227(2026, 12, 2), d227(2026, 12, 7)); n != 1 {
		t.Fatalf("다음 주 임시 집계 %d want 1", n)
	}
	// 12/7 이전에 11/30 항목이 들어오는 시점이 아니면 0 (11/30 보다 이른 12/1 → to=12/1, 11/30 포함)
	if n := count(d227(2026, 11, 29), d227(2026, 12, 7)); n != 0 {
		t.Fatalf("시작 전 주 %d want 0", n)
	}
}

// 「AS 진행」 문구와 AS 통계 박스는 같은 기준(실적 기간 끝 시점에 미완료인 접수, 이월 포함)을 쓴다.
func Test95_227_ASOpenAsOfPeriodEnd(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "cw227c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT OR IGNORE INTO orgs(org_id,org_no,org_name,short_name,is_active,sort_order) VALUES ('O03','O03','SI사업팀','SI',1,3)`,
		`INSERT INTO customers(customer_id,org_name,official_name,is_active) VALUES ('C227','학교','학교',1)`,
		`INSERT INTO work_projects(project_id,name,status,org_id) VALUES ('WP227','사업227','active','O03')`,
		// A: 11/10 접수·계속 진행(이월)  B: 11/24 접수·계속 진행  C: 11/20 접수, 11/30 완료 입력(미래)  D: 11/24 접수·11/25 완료  E: 취소
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,complete_datetime,status,org_id,project_id) VALUES
		 ('A','RA','C227','2026-11-10 10:00:00','','in_progress','O03','WP227'),
		 ('B','RB','C227','2026-11-24 10:00:00','','in_progress','O03','WP227'),
		 ('C','RC','C227','2026-11-20 10:00:00','2026-11-30 18:00:00','completed','O03','WP227'),
		 ('D','RD','C227','2026-11-24 10:00:00','2026-11-25 14:00:00','completed','O03','WP227'),
		 ('E','RE','C227','2026-11-24 10:00:00','','cancelled','O03','WP227')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	repo := NewStatsRepo(db)
	boxOpen := func(now, anchor time.Time) int {
		restore := appclock.SetFixed(now)
		defer restore()
		items, _, err := repo.ListCompanyWeeklyStatItems(CompanyWeeklyPeriod(anchor), "O03")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, it := range items {
			if it.BoxKey == "as" && !it.Done {
				n++
			}
		}
		return n
	}
	textOpen := func(now, anchor time.Time) int {
		restore := appclock.SetFixed(now)
		defer restore()
		s, err := repo.listCompanyASOpen("WP227", "O03", CompanyWeeklyPeriod(anchor))
		if err != nil {
			t.Fatal(err)
		}
		return s.N
	}
	// 11/27(금), 실적 11/23 주: 진행 = A(이월)·B·C(완료 입력이 아직 미래) = 3. 박스와 문구가 같다.
	if b, x := boxOpen(d227(2026, 11, 27), d227(2026, 11, 30)), textOpen(d227(2026, 11, 27), d227(2026, 11, 30)); b != 3 || x != 3 {
		t.Fatalf("11/23 주 박스=%d 문구=%d want 3/3", b, x)
	}
	// 12/1(화) 이후 같은 주를 다시 보면 C 는 11/30 에 완료돼 진행에서 빠진다(그 주 말 시점은 아직 미완이었으므로 이 보고서에서는 계속 3)
	if b, x := boxOpen(d227(2026, 12, 2), d227(2026, 11, 30)), textOpen(d227(2026, 12, 2), d227(2026, 11, 30)); b != 3 || x != 3 {
		t.Fatalf("지난 주 박스=%d 문구=%d want 3/3(그 주 말 기준)", b, x)
	}
	// 아직 시작하지 않은 주(회의일 12/7)는 박스도 문구도 0
	if b, x := boxOpen(d227(2026, 11, 27), d227(2026, 12, 7)), textOpen(d227(2026, 11, 27), d227(2026, 12, 7)); b != 0 || x != 0 {
		t.Fatalf("시작 전 주 박스=%d 문구=%d want 0/0", b, x)
	}
}

// 보고서 줄에서 원본으로 가는 주소: 점검 방문 업무는 방문 화면, AS 는 조치 화면, 나머지는 업무 화면.
func Test95_227_WeeklyTaskLinks(t *testing.T) {
	db, err := InitDB(filepath.Join(t.TempDir(), "cw227d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`INSERT INTO customers(customer_id,org_name,official_name,is_active) VALUES ('C1','학교','학교',1)`,
		`INSERT INTO as_receipts(as_id,as_number,customer_id,receipt_datetime,status,org_id) VALUES ('ASX','R9-1','C1','2026-11-20 10:00:00','in_progress','O01')`,
		`INSERT INTO work_tasks(task_id,work_type,title,status,org_id,source_type,source_id) VALUES
		 ('TM','maintenance','점검','waiting','O01','maintenance','mvs_abc'),
		 ('TA','as','AS','complete','O01','as','R9-1'),
		 ('TW','admin','행정','complete','O01','','')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	got, err := NewStatsRepo(db).WeeklyTaskLinks([]string{"TM", "TA", "TW", "TM", "NOPE"}, "O01")
	if err != nil {
		t.Fatal(err)
	}
	if got["TM"] != "/maintenance/visits/mvs_abc" || got["TA"] != "/as/ASX/action" || got["TW"] != "/workboard/tasks/TW" || got["NOPE"] != "" || len(got) != 3 {
		t.Fatalf("링크 %v", got)
	}
}
